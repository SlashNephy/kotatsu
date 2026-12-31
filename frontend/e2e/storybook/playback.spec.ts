import { expect, test } from '@playwright/test';

// 再生の Story で、デモの映像がデコードされて画面に出ることを検査する (#3217)。
// Storybook が demo のモードでビルドされていないと、プレイヤーがデモの映像の URL を受け付けず、エラーの表示になる。

// デモのデータは、開いた時刻を基準に作られるので、時刻を固定する。
// 時刻によっては、いちばん新しい録画が、検査のブラウザで再生できない 4K の録画になる。
const fixedTime = new Date('2026-04-01T20:30:00+09:00');

for (const story of [
  '再生-ライブ--default',
  '再生-ライブ--data-broadcast',
  '再生-タイムシフト--default',
  '再生-録画--default',
  '再生-ライブラリ--default',
]) {
  test(`${story} で映像が出る`, async ({ page }) => {
    await page.clock.setFixedTime(fixedTime);
    await page.goto(`/iframe.html?id=${encodeURIComponent(story)}&viewMode=story`);

    // 映像の大きさは、デコードした映像を受け取るまで決まらない。ブラウザによって、video か canvas のどちらかで描く。
    await expect
      .poll(
        () =>
          page.evaluate(() =>
            Math.max(
              0,
              ...[...document.querySelectorAll('video')].map((video) => video.videoWidth),
              ...[...document.querySelectorAll('canvas')].map((canvas) => canvas.width),
            ),
          ),
        { timeout: 20_000 },
      )
      .toBeGreaterThanOrEqual(1440);
  });
}
