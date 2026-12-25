import { readFileSync } from 'node:fs';

import { expect, test } from '@playwright/test';

import { waitForStory } from './storyResult';

// play の関数を持つ Story をすべて開き、play を最後まで実行できることを検査する。
// ビルドするだけでは、画面の文言や部品が変わって play が途中で止まるようになっても気づけない。

// デモのデータは、開いた時刻を基準に作られるので、時刻を固定する。
const fixedTime = new Date('2026-04-01T20:30:00+09:00');

// play を待つ上限 (storyResult.ts) より長くする。
test.describe.configure({ timeout: 60_000 });

type IndexEntry = { id: string; type: string; tags?: string[] };

// Storybook は、play の関数を持つ Story に play-fn のタグを付ける。
const index = JSON.parse(
  readFileSync(new URL('../../storybook-static/index.json', import.meta.url), 'utf8'),
) as { entries: Record<string, IndexEntry> };
const stories = Object.values(index.entries).filter(
  (entry) => entry.type === 'story' && entry.tags?.includes('play-fn') === true,
);

test('play の関数を持つ Story を index.json から見つける', () => {
  expect(stories.length).toBeGreaterThan(0);
});

test.describe('Story のエラーの検出', () => {
  // events は、Storybook がチャンネルに通知した出来事と、その引数。
  const cases: { name: string; events: Record<string, unknown[]>; want: string[] }[] = [
    {
      name: '終わりまで実行できた Story は、エラーとしない',
      events: { storyFinished: [{ status: 'success' }] },
      want: [],
    },
    {
      name: 'play が投げた例外を、DOM の一覧を除いて返す',
      events: {
        playFunctionThrewException: [
          { message: 'Unable to find the button\n\nIgnored nodes: comments\n<body />' },
        ],
        storyFinished: [{ status: 'error' }],
      },
      want: ['playFunctionThrewException: Unable to find the button'],
    },
    {
      name: 'play の間に捕まえられなかった例外を、すべて返す',
      events: {
        unhandledErrorsWhilePlaying: [[{ message: 'first' }, { message: 'second' }]],
        storyFinished: [{ status: 'error' }],
      },
      want: ['unhandledErrorsWhilePlaying: first, second'],
    },
    {
      name: '例外の通知がなくても、エラーで終わった Story を見つける',
      events: { storyFinished: [{ status: 'error' }] },
      want: ['storyFinished: error'],
    },
    {
      name: '見つからない Story は、終わりの通知を待たずに返す',
      events: { storyMissing: ['pages-none--default'] },
      want: ['storyMissing: "pages-none--default"'],
    },
  ];
  for (const { name, events, want } of cases) {
    test(name, async ({ page }) => {
      await page.evaluate((notified) => {
        Object.assign(globalThis, {
          __STORYBOOK_ADDONS_CHANNEL__: { last: (event: string) => notified[event] },
        });
      }, events);

      expect(await waitForStory(page)).toEqual(want);
    });
  }
});

for (const { id } of stories) {
  test(`${id} の play を最後まで実行できる`, async ({ page }) => {
    await page.clock.setFixedTime(fixedTime);
    await page.goto(`/iframe.html?id=${encodeURIComponent(id)}&viewMode=story`);

    expect(await waitForStory(page), id).toEqual([]);
  });
}
