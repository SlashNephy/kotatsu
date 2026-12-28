import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import '../i18n';
import { CaptureStorageFullError } from '../captures/upload';
import { mediaOf } from './playerMedia';
import { useCapture, type CaptureResult } from './PlayerTools';

// fake は、テストごとに決める、画像を作った結果 (frame) と、サーバーに送った結果 (upload)。
const fake = vi.hoisted(() => ({
  frame: (): Promise<Blob> => Promise.resolve(new Blob()),
  upload: (): Promise<void> => Promise.resolve(),
}));
// jsdom の canvas では画像を作れないので、撮る所と、保存とコピーを替える。
vi.mock('./capture', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./capture')>()),
  captureFrame: () => fake.frame(),
  withCaptureTexts: (blob: Blob) => Promise.resolve(blob),
  saveBlob: () => undefined,
  copyBlob: () => Promise.resolve(),
}));
vi.mock('../captures/upload', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../captures/upload')>()),
  uploadCapture: () => fake.upload(),
}));

afterEach(() => {
  cleanup();
  fake.frame = () => Promise.resolve(new Blob());
  fake.upload = () => Promise.resolve();
});

// take は、action でキャプチャを撮り、結果と、映像の上に出したものと、ボタンのツールチップに出したものを返す。
async function take(action: 'save' | 'copy') {
  const showFlash = vi.fn();
  const { result } = renderHook(() =>
    useCapture({
      frameRef: { current: document.createElement('div') },
      media: () => mediaOf(document.createElement('video')),
      serviceName: '局A',
      programName: '番組',
      captureTime: () => 0,
      showFlash,
    }),
  );
  let outcome: CaptureResult = null;
  await act(async () => {
    outcome = await result.current.capture(action);
  });

  return {
    outcome,
    flashes: showFlash.mock.calls.map(([text]) => text),
    tooltip: result.current.message,
  };
}

describe('useCapture', () => {
  test('残せたら、映像の上には何も出さない', async () => {
    expect(await take('save')).toEqual({ outcome: 'saved', flashes: [], tooltip: null });
  });

  // 操作バーを隠している間はツールチップが見えないので、失敗は映像の上に出す。
  test.each([
    {
      name: 'サーバーに残せなければ',
      error: new Error('failed to upload the capture: 500'),
      message: 'キャプチャをサーバーに残せませんでした',
    },
    {
      name: 'サーバーの空き容量が少なければ',
      error: new CaptureStorageFullError('the server is low on free space'),
      message: 'サーバーの空き容量が少ないため、キャプチャをサーバーに残せませんでした',
    },
  ])('$name、保存は続け、残せなかったことを映像の上に出す', async ({ error, message }) => {
    fake.upload = () => Promise.reject(error);

    expect(await take('save')).toEqual({ outcome: 'saved', flashes: [message], tooltip: null });
  });

  test('サーバーに残せなくても、コピーできたことは通知する', async () => {
    fake.upload = () => Promise.reject(new Error('failed to upload the capture: 500'));

    expect(await take('copy')).toEqual({
      outcome: 'copied',
      flashes: ['キャプチャをサーバーに残せませんでした'],
      tooltip: '画像をコピーしました',
    });
  });

  test('撮れなければ、撮れなかったことを映像の上に出す', async () => {
    fake.frame = () => Promise.reject(new Error('no picture'));

    expect(await take('save')).toEqual({
      outcome: 'failed',
      flashes: ['キャプチャできませんでした'],
      tooltip: null,
    });
  });
});
