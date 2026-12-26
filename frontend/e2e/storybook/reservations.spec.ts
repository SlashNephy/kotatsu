import { expect, test } from '@playwright/test';

// 予約の行は、番組名のリンクの押せる範囲を行の全体に広げている。jsdom は要素の重なりを見ないので、
// 行の中のほかのリンクがその範囲に覆われずに押せることを、ブラウザで確認する。

// links は、競合した予約の行にある、番組名のほかのリンク。相手の番組名は行の番組名と似るので、移る先で選ぶ。
const links = [
  { name: '比較する画面', href: '/reservations/conflicts/' },
  { name: 'チューナーを取り合っている相手', href: 'reservation=Reservation%3Apeer-0' },
];

for (const viewport of [
  { width: 375, height: 812 },
  { width: 1280, height: 800 },
]) {
  test.describe(`幅 ${viewport.width}px`, () => {
    test.use({ viewport });

    for (const { name, href } of links) {
      test(`競合した予約の行の、${name}へのリンクを押せる`, async ({ page }) => {
        await page.goto(
          `/iframe.html?id=${encodeURIComponent('ページ-予約--attention')}&viewMode=story`,
        );
        const link = page.locator('[data-attention]').first().locator(`a[href*="${href}"]`);
        await expect(link).toBeVisible();

        // trial は、押す位置にほかの要素が重なっていないことだけを確認し、押さない。
        await link.click({ trial: true, timeout: 2_000 });
      });
    }
  });
}
