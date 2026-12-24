import { readFileSync } from 'node:fs';

import type { Page } from '@playwright/test';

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

// saveRecording は、端末に保存し終えた録画 (#480) を、OPFS に直に書く。
export async function saveRecording(page: Page): Promise<void> {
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
}
