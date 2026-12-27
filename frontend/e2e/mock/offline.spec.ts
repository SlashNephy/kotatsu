import { expect, test } from '@playwright/test';

import { saveRecording } from './savedRecording';

// 端末に保存した録画 (#480) は、サーバーにつながらなくても、一覧と再生の画面を開ける。
// 保存の操作は tenban の録画を要るので、ここでは保存し終えた状態を OPFS に直に書き、
// Service Worker がプリキャッシュした外枠と変換のプレイヤーだけで、オフラインで再生できることを確認する。
// ブラウザ内でデコードする経路の WebAssembly も、オフラインで読めることを確認する (#2401)。

test('端末に保存した録画を、オフラインで一覧して再生できる', async ({ page, context }) => {
  // 下で長さが決まるまで 30 秒待つので、テスト全体の上限も既定 (30 秒) より延ばす。
  test.setTimeout(60_000);
  // 変換のプレイヤーの長さで確認するので、画質を変換に固定する。画質の「自動」は、デコードできるブラウザでは
  // デコードする経路を選ぶ (#2164)。
  await page.addInitScript(() => localStorage.setItem('kotatsu.player.quality', 'original'));
  await page.goto('/');
  // 外枠をプリキャッシュし終えるまで待つ。
  await page.evaluate(async () => {
    await navigator.serviceWorker.ready;
  });
  await saveRecording(page);

  await context.setOffline(true);
  await page.reload();
  // オフラインでは自分のユーザーを読めないので、ヘッダーには、保存した録画へのリンクだけが出る。
  await page.getByRole('link', { name: '端末の録画' }).click();
  await expect(page.getByText('オフラインの番組')).toBeVisible();
  await page.getByRole('link', { name: 'オフライン再生' }).click();

  // 変換のプレイヤーは、保存したファイルを Range で読むので、ファイル全体の長さが video の長さになる。
  // プレイヤーを読み込んで長さが決まるまでに、CPU の少ない CI では、既定の上限 (5 秒) を超えることがある。
  const video = page.locator('video');
  await expect
    .poll(() => video.evaluate((element: HTMLVideoElement) => element.duration), {
      timeout: 30_000,
    })
    .toBeCloseTo(64, 0);

  // ブラウザ内でデコードする経路 (#1516) の WebAssembly も、オフラインで読める (#2401)。
  // 端末に保存した録画の再生でも、画質の「自動」はデコードできる端末でこの経路を選ぶので (#2164)、オフラインの再生がこの経路で始まる。
  // このテストは変換の経路で再生するので、プレイヤーが読むのと同じ URL を、Service Worker から読めるかで確認する。
  for (const url of [
    '/mpeg2-decoder/decoder.wasm',
    '/mpeg2-decoder/threads/decoder.wasm',
    '/ffmpeg/decoder.wasm',
  ]) {
    const compiled = await page.evaluate(async (target) => {
      const response = await fetch(target);
      if (!response.ok) {
        return `HTTP ${response.status}`;
      }
      await WebAssembly.compileStreaming(response);

      return 'ok';
    }, url);
    expect(compiled, url).toBe('ok');
  }
});
