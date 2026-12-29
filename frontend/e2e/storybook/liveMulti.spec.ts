import { expect, type Page, test } from '@playwright/test';

// 並べて見る画面 (/live/multi) の枚が狭くても、操作バーのボタンが枚の外にはみ出さないことを検査する (#3287)。
// 詰め方はコンテナクエリで決めるので、jsdom でなくブラウザで確認する。

const tiles = '[data-tile]';

// open は、Story を開き、count 枚の操作バーがそろうのを待つ。1 枚目は、再生のボタンがある (タイムシフトのバッファがある) 枚。
async function open(page: Page, story: string, count: number) {
  await page.goto(
    `/iframe.html?id=${encodeURIComponent(`再生-並べて見る--${story}`)}&viewMode=story`,
  );
  await expect(page.locator(tiles)).toHaveCount(count, { timeout: 20_000 });
  await expect(
    page.locator(tiles).first().getByRole('slider', { name: '再生位置', includeHidden: true }),
  ).toHaveCount(1);
}

// overflows は、操作バーに出ている操作のうち、プレイヤーの枠からはみ出したものの名前を返す。
const overflows = (page: Page) =>
  page.locator(tiles).evaluateAll((bars) =>
    bars.flatMap((bar, index) => {
      const frame = bar.parentElement!.getBoundingClientRect();

      return [...bar.querySelectorAll('button, [role="slider"]')]
        .filter((element) => element.getClientRects().length > 0)
        .filter((element) => {
          const box = element.getBoundingClientRect();

          return box.left < frame.left - 1 || box.right > frame.right + 1;
        })
        .map((element) => `${index}: ${element.getAttribute('aria-label')}`);
    }),
  );

for (const { story, count, widths } of [
  { story: 'two-services', count: 2, widths: [320, 360, 390, 480, 620, 700, 760, 1280] },
  { story: 'five-services', count: 5, widths: [320, 390, 844] },
]) {
  for (const width of widths) {
    test(`${count} 局を幅 ${width}px に並べても、操作バーが枚からはみ出さない`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height: 844 });
      await open(page, story, count);

      expect(await overflows(page)).toEqual([]);

      // 音のボタンにフォーカスを移すと音量のスライダーが広がるので、広がった後も確認する。
      const mute = page
        .locator(tiles)
        .first()
        .getByRole('button', { name: /^ミュート/ });
      if (await mute.isVisible()) {
        await mute.focus();
        await page.waitForTimeout(300);
        expect(await overflows(page)).toEqual([]);
      }
    });
  }
}

test('狭い枚で操作バーから外した操作を、設定のメニューから使える', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page, 'two-services', 2);
  const bar = page.locator(tiles).first();
  await expect(bar.getByRole('button', { name: '字幕', exact: true })).toBeHidden();

  await bar.getByRole('button', { name: '設定', exact: true }).focus();
  await page.keyboard.press('Enter');
  const captions = bar.getByRole('switch', { name: '字幕', exact: true });
  await expect(captions).toBeVisible();
  const before = await captions.isChecked();
  await captions.press('Space');
  await expect(captions).toBeChecked({ checked: !before });
  await expect(bar.getByRole('button', { name: '画像を保存' })).toBeVisible();
  await expect(bar.getByRole('slider', { name: '音量' })).toBeVisible();
});

test('2 行目の狭い枚で開いた設定のメニューに、枚を外すボタンやマークが重ならない', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 600 });
  await open(page, 'five-services', 5);
  // 5 枚目は 2 行目にあり、画面の下が狭いので、メニューは 1 行目の枚の上に開く。
  const bar = page.locator(tiles).nth(4);
  await bar.getByRole('button', { name: '設定', exact: true }).focus();
  await page.keyboard.press('Enter');
  const menu = bar.getByRole('dialog');
  await expect(menu.getByRole('button', { name: '画像を保存' })).toBeVisible();

  // メニューの見えている範囲に等間隔に取った点のうち、メニューの外の要素が上にある点を数える。
  const covered = await menu.evaluate((element) => {
    const box = element.getBoundingClientRect();
    let count = 0;
    for (let x = box.left + 16; x < box.right - 16; x += 4) {
      for (let y = box.top + 16; y < box.bottom - 16; y += 4) {
        const top = document.elementFromPoint(x, y);
        if (top !== null && !element.contains(top)) {
          count++;
        }
      }
    }

    return count;
  });
  expect(covered).toBe(0);
});
