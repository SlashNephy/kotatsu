import { afterEach, describe, expect, test, vi } from 'vitest';

import {
  captureMetadata,
  CaptureStorageFullError,
  uploadCapture,
  type CaptureInfo,
} from './upload';

const live: CaptureInfo = {
  time: Date.UTC(2026, 9, 10, 3, 0, 0),
  takenAt: Date.UTC(2026, 9, 10, 3, 0, 5),
  serviceName: 'ＮＨＫ総合',
  programName: 'ニュース',
  recordingId: null,
  position: null,
  caption: 'こんにちは',
};

describe('captureMetadata', () => {
  test.each([
    {
      name: 'ライブでは、録画と再生位置を送らない',
      info: { ...live, position: 12 },
      want: { recordingId: null, libraryFile: null, position: null },
    },
    {
      name: '録画では、録画と再生位置を送る',
      info: { ...live, recordingId: 'UmVjb3JkaW5nOjE', position: 12.5 },
      want: { recordingId: 'UmVjb3JkaW5nOjE', libraryFile: null, position: 12.5 },
    },
    {
      name: 'ライブラリのファイルでは、ファイルと再生位置を送る (#2931)',
      info: { ...live, libraryFile: 'TGlicmFyeUZpbGU6MQ', position: 30 },
      want: { recordingId: null, libraryFile: 'TGlicmFyeUZpbGU6MQ', position: 30 },
    },
  ])('$name', ({ info, want }) => {
    expect(captureMetadata(info)).toEqual({
      serviceName: 'ＮＨＫ総合',
      programName: 'ニュース',
      caption: 'こんにちは',
      broadcastAt: '2026-10-10T03:00:00.000Z',
      takenAt: '2026-10-10T03:00:05.000Z',
      ...want,
    });
  });
});

describe('uploadCapture', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  test.each([
    { name: '空き容量が少なければ、ほかの失敗と見分けられる', status: 507, storageFull: true },
    { name: 'ほかの失敗', status: 500, storageFull: false },
  ])('$name', async ({ status, storageFull }) => {
    vi.stubGlobal('fetch', vi.fn<typeof fetch>().mockResolvedValue(new Response('', { status })));

    const error: unknown = await uploadCapture(new Blob(), live).catch((caught: unknown) => caught);

    expect(error).toBeInstanceOf(Error);
    expect(error instanceof CaptureStorageFullError).toBe(storageFull);
  });
});
