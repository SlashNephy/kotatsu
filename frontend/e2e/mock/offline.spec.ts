import { readFileSync } from 'node:fs';

import { expect, test } from '@playwright/test';

// 端末に保存した録画 (#480) は、サーバーにつながらなくても、一覧と再生の画面を開ける。
// 保存の操作は tenban の録画を要るので、ここでは保存し終えた状態を OPFS に直に書き、
// Service Worker がプリキャッシュした外枠と変換のプレイヤーだけで、オフラインで再生できることを確認する。
// ブラウザ内でデコードする経路の WebAssembly も、オフラインで読めることを確認する (#2401)。

// stream は、静的なデモの合成の映像 (64.064 秒)。
const stream = readFileSync(new URL('../../demo/stream.m2ts', import.meta.url));

const meta = {
  version: 1,
  id: 'Recording:offline-e2e',
  name: 'オフラインの番組',
  serviceName: 'テスト局',
  startAt: '2026-10-31T12:00:00Z',
  endAt: '2026-10-31T12:01:04Z',
  recordedFrom: '2026-10-31T12:00:00Z',
  recordedUntil: '2026-10-31T12:01:04Z',
  gaps: [],
  size: stream.byteLength,
  jikkyo: false,
  timeZone: 'Asia/Tokyo',
  savedAt: '2026-11-01T00:00:00Z',
};

test('端末に保存した録画を、オフラインで一覧して再生できる', async ({ page, context }) => {
  // 変換のプレイヤーの長さで確認するので、画質を変換に固定する。画質の「自動」は、デコードできるブラウザでは
  // デコードする経路を選ぶ (#2164)。
  await page.addInitScript(() => localStorage.setItem('kotatsu.player.quality', 'original'));
  await page.goto('/');
  // 外枠をプリキャッシュし終えるまで待つ。
  await page.evaluate(async () => {
    await navigator.serviceWorker.ready;
  });
  await page.evaluate(
    async ({ meta, video }) => {
      const root = await navigator.storage.getDirectory();
      const recordings = await root.getDirectoryHandle('offline-recordings', { create: true });
      const directory = await recordings.getDirectoryHandle(meta.id, { create: true });
      const write = async (name: string, data: BufferSource | string) => {
        const writable = await (
          await directory.getFileHandle(name, { create: true })
        ).createWritable();
        await writable.write(data);
        await writable.close();
      };
      await write(
        'video.m2ts',
        Uint8Array.from(atob(video), (c) => c.charCodeAt(0)),
      );
      await write('meta.json', JSON.stringify(meta));
    },
    { meta, video: stream.toString('base64') },
  );

  await context.setOffline(true);
  await page.reload();
  // オフラインでは自分のユーザーを読めないので、ヘッダーには、保存した録画へのリンクだけが出る。
  await page.getByRole('link', { name: '端末の録画' }).click();
  await expect(page.getByText('オフラインの番組')).toBeVisible();
  await page.getByRole('link', { name: 'オフライン再生' }).click();

  // 変換のプレイヤーは、保存したファイルを Range で読むので、ファイル全体の長さが video の長さになる。
  const video = page.locator('video');
  await expect
    .poll(() => video.evaluate((element: HTMLVideoElement) => element.duration))
    .toBeCloseTo(64, 0);

  // ブラウザ内でデコードする経路 (#1516) の WebAssembly も、オフラインで読める (#2401)。
  // 端末に保存した録画の再生でも、画質の「自動」はデコードできる端末でこの経路を選ぶので (#2164)、オフラインの再生がこの経路で始まる。
  // このテストは変換の経路で再生するので、プレイヤーが読むのと同じ URL を、Service Worker から読めるかで確認する。
  for (const url of ['/mpeg2-decoder/decoder.wasm', '/ffmpeg/decoder.wasm']) {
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
