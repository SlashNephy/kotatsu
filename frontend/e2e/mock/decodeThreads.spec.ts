import { expect as baseExpect, test } from '@playwright/test';

import { saveRecording } from './savedRecording';

// ブラウザ内でデコードする経路 (設計書 7.2) は、crossOriginIsolated の画面では、複数のスレッドで映像をデコードする。
// どちらの画面でも再生でき、実際に使っているスレッドの数が再生の情報に出ることを確認する。

// Service Worker が答えると、差し替えたヘッダーが付かない。
test.use({ serviceWorkers: 'block' });

// CI のランナーは、ほかのテストと並べて流すと、画面の表示とデコードが遅れ、既定の 5 秒を超えることがある。
const expect = baseExpect.configure({ timeout: 30_000 });

// スレッドの数は論理コアの半分なので、crossOriginIsolated の画面の確認には、論理コアが 4 つ以上の端末が要る。
for (const { name, isolated, shown } of [
  {
    name: 'crossOriginIsolated の画面では、複数のスレッドでデコードする',
    isolated: true,
    shown: /^独自実装（[2-4]スレッド）$/,
  },
  {
    name: 'ほかの画面では、1 スレッドでデコードする',
    isolated: false,
    shown: '独自実装（1スレッド）',
  },
]) {
  test(name, async ({ page }) => {
    test.slow();
    await page.route('**/*', async (route) => {
      const response = await route.fetch();
      const headers = response.headers();
      delete headers['cross-origin-opener-policy'];
      delete headers['cross-origin-embedder-policy'];
      await route.fulfill({
        response,
        headers: isolated
          ? {
              ...headers,
              'cross-origin-opener-policy': 'same-origin',
              'cross-origin-embedder-policy': 'require-corp',
            }
          : headers,
      });
    });
    await page.addInitScript(() => localStorage.setItem('kotatsu.player.quality', 'decoded'));
    // 一覧を読み終える前に書くと、書きかけの録画とみなして消されることがあるので、読み終えるまで待つ。
    await page.goto('/offline');
    await expect(page.getByText('端末に保存した録画はありません')).toBeVisible();
    expect(await page.evaluate(() => crossOriginIsolated)).toBe(isolated);
    await saveRecording(page);
    await page.reload();
    await page.getByRole('link', { name: '再生' }).click();
    await page.getByText('情報', { exact: true }).click();

    await expect(page.getByText(shown)).toBeVisible();
    // 放送の映像は、デコードした絵から読む。デコードできなければ「-」のままになる。
    await expect(page.locator('dt', { hasText: '放送の映像' }).locator('+ dd')).toHaveText(
      /\d+[^\d]+\d+/,
    );
  });
}
