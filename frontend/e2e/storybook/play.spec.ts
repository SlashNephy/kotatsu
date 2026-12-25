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

for (const { id } of stories) {
  test(`${id} の play を最後まで実行できる`, async ({ page }) => {
    await page.clock.setFixedTime(fixedTime);
    await page.goto(`/iframe.html?id=${encodeURIComponent(id)}&viewMode=story`);

    expect(await waitForStory(page), id).toEqual([]);
  });
}
