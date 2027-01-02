import { expect, test, type Locator, type Page } from '@playwright/test';

import { waitForStory } from './storyResult';

// Mantine を更新すると、部品が使う変数や既定の動作が変わり、futon の色や操作を上書きすることがある (#3114)。
// jsdom は CSS の変数を計算しないので、部品に実際に付く色と、マウスやキーボードの操作を、ブラウザで確認する。

// 同じタブで続けて画面を開くので、Service Worker を使わない。前の画面が登録した Service Worker の有効化が終わらないと、
// 次の画面の HTML が届かず、時間切れになる (#3482)。Service Worker が流す映像は、ここの検査では使わない。
test.use({ serviceWorkers: 'block' });

async function open(page: Page, id: string, colorScheme: 'light' | 'dark' = 'light') {
  await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' });
  // デモのデータは開いた時刻から作られるので、時刻を固定する。
  await page.clock.setFixedTime(new Date('2026-04-01T20:30:00+09:00'));
  await page.goto(`/iframe.html?id=${encodeURIComponent(id)}&viewMode=story`);
  expect(await waitForStory(page)).toEqual([]);
  await page.evaluate(
    (scheme) => document.documentElement.setAttribute('data-mantine-color-scheme', scheme),
    colorScheme,
  );
}

// luminance は、部品の背景の明るさ (相対輝度) を返す。
// 透けた色は、下の色を重ねないと明るさが決まらないので、失敗にする。
async function luminance(locator: Locator): Promise<number> {
  return await locator.evaluate((element) => {
    const { backgroundColor } = getComputedStyle(element);
    const channels = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(backgroundColor);
    if (channels === null) {
      throw new Error(`background is not an opaque rgb() color: ${backgroundColor}`);
    }
    const [r = 0, g = 0, b = 0] = channels.slice(1).map((value) => {
      const c = Number(value) / 255;

      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });

    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  });
}

test('ダークテーマのカードは、背景より明るく、メニューの項目はポインターを載せると色が変わる', async ({
  page,
}) => {
  await open(page, 'ページ-設定-プレイヤー--default', 'dark');
  expect(await luminance(page.locator('.mantine-Card-root').first())).toBeGreaterThan(
    await luminance(page.locator('body')),
  );

  await open(page, 'ページ-ドラマ--status-menu', 'dark');
  const menu = page.getByRole('menu');
  const item = menu.locator('[role="menuitem"]:enabled').nth(1);
  await item.hover();
  expect(await luminance(item)).toBeGreaterThan(await luminance(menu));
});

for (const colorScheme of ['light', 'dark'] as const) {
  test(`${colorScheme} の赤いボタンは白い文字で、押せない部品は元の色を残さず同じ灰色になる`, async ({
    page,
  }) => {
    await open(page, 'ページ-管理-保存先--missing-found', colorScheme);
    await expect(page.getByRole('button', { name: /件をDBから削除/ })).toHaveCSS(
      'color',
      'rgb(255, 255, 255)',
    );

    await open(page, 'ページ-設定-プレイヤー--default', colorScheme);
    const disabled = page.locator('.mantine-Select-input:disabled').first();
    const disabledColor = await disabled.evaluate(
      (element) => getComputedStyle(element).backgroundColor,
    );
    const track = page.locator('.mantine-Switch-input:disabled + .mantine-Switch-track').first();
    await expect(track).toHaveCSS('background-color', disabledColor);
    await expect(page.locator('.mantine-Switch-root[data-disabled]').first()).toHaveCSS(
      'opacity',
      '1',
    );
    // ボタンの灰色は、Select や Switch とは別に指定している。
    await open(page, 'ページ-管理-ユーザー--default', colorScheme);
    await expect(page.getByRole('button', { name: 'ユーザーを作成' })).toHaveCSS(
      'background-color',
      disabledColor,
    );
  });
}

// textContrast は、部品の文字と地のコントラスト比を返す。
// 透けた地は、下にある部品の地に重ねた色で計算する。
async function textContrast(locator: Locator): Promise<number> {
  return await locator.evaluate((element) => {
    const context = document
      .createElement('canvas')
      .getContext('2d', { willReadFrequently: true })!;
    const paint = (color: string) => {
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
      const [r = 0, g = 0, b = 0] = [...context.getImageData(0, 0, 1, 1).data].map((value) => {
        const c = value / 255;

        return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      });

      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const backgrounds: string[] = [];
    for (let current: Element | null = element; current !== null; current = current.parentElement) {
      backgrounds.unshift(getComputedStyle(current).backgroundColor);
    }
    const background = backgrounds.map(paint).at(-1)!;
    const text = paint(getComputedStyle(element).color);

    return (Math.max(text, background) + 0.05) / (Math.min(text, background) + 0.05);
  });
}

for (const colorScheme of ['light', 'dark'] as const) {
  test(`${colorScheme} のメニューの赤い項目は、選んでいるときも文字が 4.5:1 を満たす`, async ({
    page,
  }) => {
    await open(page, 'ページ-ドラマ--status-menu', colorScheme);
    const item = page.getByRole('menuitem', { name: '視聴管理から削除' });
    expect(await textContrast(item)).toBeGreaterThanOrEqual(4.5);

    const background = await item.evaluate((element) => getComputedStyle(element).backgroundColor);
    await item.hover();
    await expect(item).not.toHaveCSS('background-color', background);
    expect(await textContrast(item)).toBeGreaterThanOrEqual(4.5);

    // ポインターを外して元の地に戻してから、キーボードで選ぶ。
    await page.mouse.move(0, 0);
    await expect(item).toHaveCSS('background-color', background);
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('End');
    await expect(item).toBeFocused();
    await expect(item).not.toHaveCSS('background-color', background);
    expect(await textContrast(item)).toBeGreaterThanOrEqual(4.5);
  });
}

test('番組の詳細の文字を、マウスで選べる', async ({ page }) => {
  await open(page, 'ページ-番組表-番組の詳細--on-air');
  const drawer = page.getByRole('dialog');
  const box = (await drawer.getByRole('heading', { name: 'ねこの町を歩く' }).boundingBox())!;

  await page.mouse.move(box.x + 2, box.y + 8);
  await page.mouse.down();
  await page.mouse.move(box.x + 100, box.y + 8, { steps: 10 });
  await page.mouse.up();

  expect(await page.evaluate(() => getSelection()?.toString())).not.toBe('');
  await expect(drawer).toBeVisible();
});

test('プレイヤーの右クリックメニューを、Esc で閉じる', async ({ page }) => {
  await open(page, '再生--in-cm');
  await page
    .locator('[data-controls-visible]')
    .click({ button: 'right', position: { x: 200, y: 120 } });
  await expect(page.getByRole('menu')).toBeVisible();

  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
});
