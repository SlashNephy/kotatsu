import { expect, test } from '@playwright/test';

import { findLayoutIssues } from './layoutIssues';

// 長い文字列と、省いてよい項目のない場合の Story を開き、部品がはみ出さず、中の要素が重ならないことを検査する (#2967)。

// デモのデータは、開いた時刻を基準に作られるので、時刻を固定する。
const fixedTime = new Date('2026-04-01T20:30:00+09:00');

const programs = '[data-program-id]';
const serviceHeaders = '[data-testid="guide-service-header"]';
const recordings = '[data-recording-id]';

// programNames と serviceNames は、差し替えた文字列 (src/storybook/longText.ts) の一部。画面に届いたことを確認するのに使う。
const programNames = ['KOTATSUKOTATSU', '冬の夜長のこたつ会議'];
const serviceNames = ['KOTATSUKOTATSU', 'こたつテレビジョン放送'];

// targets は、検査する Story と部品。texts は、部品のどれかに出ているはずの文字列。
const targets = [
  ...['long-text', 'long-text-compact', 'long-text-without-options'].flatMap((story) => [
    { story: `ページ-番組表--${story}`, selector: programs, texts: programNames },
    { story: `ページ-番組表--${story}`, selector: serviceHeaders, texts: serviceNames },
  ]),
  ...['long-text', 'long-text-without-options'].map((story) => ({
    story: `ページ-録画--${story}`,
    selector: recordings,
    texts: [...programNames, ...serviceNames],
  })),
];

// 録画のカードが横に 2 つ並ぶスマートフォンの幅と、パソコンの幅で検査する。
for (const viewport of [
  { width: 375, height: 812 },
  { width: 1280, height: 800 },
]) {
  test.describe(`幅 ${viewport.width}px`, () => {
    test.use({ viewport });

    for (const { story, selector, texts } of targets) {
      test(`${story} の ${selector} がはみ出さず重ならない`, async ({ page }) => {
        await page.clock.setFixedTime(fixedTime);
        await page.goto(`/iframe.html?id=${encodeURIComponent(story)}&viewMode=story`);
        const parts = page.locator(selector);
        for (const text of texts) {
          await expect(parts.filter({ hasText: text }).first()).toBeVisible();
        }
        await page.evaluate(() => document.fonts.ready);

        expect(await parts.evaluateAll(findLayoutIssues)).toEqual([]);
      });
    }
  });
}

test('1 行で省略する番組名は、マークが収まらなくても 1 行の高さのままにする', async ({ page }) => {
  await page.goto('/iframe.html?id=futon-programtitle--truncated&viewMode=story');
  const title = page.getByTestId('truncated-title');
  await expect(title).toContainText('KOTATSU');

  const { height, lineHeight } = await title.evaluate((element) => ({
    height: element.getBoundingClientRect().height,
    lineHeight: Number.parseFloat(getComputedStyle(element).lineHeight),
  }));
  expect(Math.abs(height - lineHeight)).toBeLessThanOrEqual(1);
});

test('ジョブの状態のタブの数を、タブが並びきらない幅でも省略しない', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto(
    `/iframe.html?id=${encodeURIComponent('ページ-管理-ジョブ--running')}&viewMode=story`,
  );
  const count = page.getByRole('tab', { name: '完了 1520' }).getByText('1520', { exact: true });
  await expect(count).toBeAttached();

  const { shown, needed } = await count.evaluate((element) => ({
    shown: element.clientWidth,
    needed: element.scrollWidth,
  }));
  expect(shown).toBe(needed);
});

// タグの有無や、日時とマークの折り返しが違う録画が並んでも、局名の高さをそろえる。
for (const { story, width } of [
  { story: 'ページ-録画--default', width: 1280 },
  { story: 'ページ-録画--caption-matches', width: 1280 },
  { story: 'ページ-録画--card-states', width: 390 },
  { story: 'ページ-ホーム--default', width: 1280 },
]) {
  test(`${story} の横に並んだ録画のカードで、局名の高さがそろう`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.clock.setFixedTime(fixedTime);
    await page.goto(`/iframe.html?id=${encodeURIComponent(story)}&viewMode=story`);
    const cards = page.locator('[data-recording-id]:visible');
    await expect(cards.nth(1)).toBeVisible();
    await page.evaluate(() => document.fonts.ready);

    // rows は、カードの上端の位置ごとに、並んだカードの局名の位置を集めたもの。
    const rows = await cards.evaluateAll((elements) => {
      const found: Record<string, number[]> = {};
      for (const element of elements) {
        const top = Math.round(element.getBoundingClientRect().top);
        const service = element.querySelector('[data-recording-service]');
        (found[top] ??= []).push(Math.round(service?.getBoundingClientRect().top ?? Number.NaN));
      }

      return Object.values(found);
    });
    expect(rows.some((row) => row.length > 1)).toBe(true);
    expect(rows.map((row) => new Set(row).size)).toEqual(rows.map(() => 1));
  });
}

// 最近の録画は、カラムの数によらず 2 行に並べ、最後の行に空きを作らない。
for (const { width, columns } of [
  { width: 390, columns: 2 },
  { width: 800, columns: 3 },
  { width: 1280, columns: 4 },
]) {
  test(`幅 ${width}px のホームで、最近の録画が ${columns} カラム × 2 行に並ぶ`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    await page.clock.setFixedTime(fixedTime);
    await page.goto(
      `/iframe.html?id=${encodeURIComponent('ページ-ホーム--no-continue-watching')}&viewMode=story`,
    );
    const cards = page.locator('[data-recording-id]:visible');
    await expect(cards.first()).toBeVisible();

    // rows は、カードの上端の位置ごとに、並んだカードを数えたもの。
    const rows = await cards.evaluateAll((elements) => {
      const found: Record<string, number> = {};
      for (const element of elements) {
        const top = Math.round(element.getBoundingClientRect().top);
        found[top] = (found[top] ?? 0) + 1;
      }

      return Object.values(found);
    });
    expect(rows).toEqual([columns, columns]);
  });
}

// 検査の関数が崩れを見つけ、意図した表示を崩れとしないことを確認する。
test.describe('はみ出しと重なりの検出', () => {
  const word = 'KOTATSU'.repeat(10);

  for (const { name, html, want } of [
    {
      name: '折り返せない文字列のはみ出しを見つける',
      html: `<div data-part style="width: 100px; overflow: hidden">${word}</div>`,
      want: [/^overflow: <div>/],
    },
    {
      name: '折り返す文字列は、はみ出しとしない',
      html: `<div data-part style="width: 100px; overflow-wrap: anywhere">${word}</div>`,
      want: [],
    },
    {
      name: '省略の表示は、はみ出しとしない',
      html: `<div data-part style="width: 100px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis">${word}</div>`,
      want: [],
    },
    {
      name: '省略で文字が読めない幅まで縮んだ要素を見つける',
      html: '<div data-part style="width: 16px; font-size: 16px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis">再放送</div>',
      want: [/^unreadable: <div> "再放送"/],
    },
    {
      name: '余白を除くと文字が読めない幅の要素を見つける',
      html: '<div data-part style="box-sizing: border-box; width: 40px; padding: 0 12px; font-size: 16px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis">再放送</div>',
      want: [/^unreadable: <div> "再放送"/],
    },
    {
      name: '切り取らない要素の省略の指定は効かないので、はみ出しを見つける',
      html: `<div data-part style="width: 100px; white-space: nowrap; text-overflow: ellipsis">${word}</div>`,
      want: [/^overflow: <div>/],
    },
    {
      name: '横だけを切り取る要素では、縦の重なりを見つける',
      html: '<div data-part><p style="margin: 0; height: 20px; line-height: 20px; overflow-x: clip">番組名<br>2 行目</p><p style="margin: 0; line-height: 20px">サービス名</p></div>',
      want: [/^overlap: <p> "番組名2 行目" and <p> "サービス名"/],
    },
    {
      name: '横にスクロールする要素は、はみ出しとしない',
      html: `<div data-part style="width: 100px; overflow-x: auto">${word}</div>`,
      want: [],
    },
    {
      name: '部品の中の文字の重なりを見つける',
      html: '<div data-part><p style="margin: 0">番組名</p><p style="margin: -12px 0 0">サービス名</p></div>',
      want: [/^overlap: <p> "番組名" and <p> "サービス名"/],
    },
    {
      name: '切り取られて見えない文字は、重なりとしない',
      html: '<div data-part><p style="margin: 0; height: 20px; line-height: 20px; overflow: hidden">番組名<br>2 行目</p><p style="margin: 0">サービス名</p></div>',
      want: [],
    },
    {
      name: '絶対配置で重ねた要素は、重なりとしない',
      html: '<div data-part style="position: relative">番組名<span style="position: absolute; left: 0">視聴済み</span></div>',
      want: [],
    },
    {
      name: '並んだ部品の重なりを見つける',
      html: '<div data-part style="height: 40px">一つ目</div><div data-part style="height: 40px; margin-top: -10px">二つ目</div>',
      want: [/^overlap: <div> "一つ目" and <div> "二つ目"/],
    },
    {
      name: '接しているだけの部品は、重なりとしない',
      html: '<div data-part style="height: 40px">一つ目</div><div data-part style="height: 40px">二つ目</div>',
      want: [],
    },
  ]) {
    test(name, async ({ page }) => {
      await page.setContent(html);
      const issues = await page.locator('[data-part]').evaluateAll(findLayoutIssues);

      expect(issues).toEqual(want.map((pattern) => expect.stringMatching(pattern)));
    });
  }
});
