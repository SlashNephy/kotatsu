import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { GraphQLRequestError } from '../relay/requestError';
import { Route } from '../routes/play/live/$serviceId';
import { createDemoEnvironment, createTestEnvironment, renderRoute } from '../test/route';

// 端末の能力は、ブラウザの中で変換する経路だけを使えるものにする。
vi.mock('./capabilities', () => ({
  detectCapabilities: () => ({
    convert: true,
    hls: false,
    hevc: false,
    hevcUhd: false,
    decode: false,
  }),
}));

// 映像のプレイヤーは、読んでいるかどうかだけを示し、押すと接続が切れたことを通知するものに替える。
vi.mock('./TsPlayer', () => ({
  TsPlayer: ({ url, onError }: { url: string | null; onError: () => void }) => (
    <button type="button" onClick={onError}>
      {url === null ? '読んでいない' : '読んでいる'}
    </button>
  ),
}));

const signedOut = 'ログインしていません。ログインしてから開いてください';
const streamEnded = 'チューナーサーバーとの接続が切れました';

// openLive は、ライブ視聴の画面を開く。failure を入れると、視聴が切れた理由の読み込みを、そのエラーで失敗させる。
// failed は失敗させた回数。
async function openLive() {
  const recordings: { failure: Error | null; failed: number } = { failure: null, failed: 0 };
  const demo = createDemoEnvironment();
  const environment = createTestEnvironment((request, variables) => {
    if (recordings.failure !== null && request.name === 'ServiceIdRecordingsQuery') {
      recordings.failed++;

      return recordings.failure;
    }

    return demo
      .getNetwork()
      .execute(request, variables, {})
      .toPromise()
      .then((result) => result!);
  });
  await renderRoute(Route, '/play/live/$serviceId', '/play/live/Service:1024', environment);
  await screen.findByRole('button', { name: '読んでいる' });
  // つなぎ直すまでの秒を早送りする。画面を開き終えるまでは、本物の時計で待つ。
  vi.useFakeTimers({ shouldAdvanceTime: true });

  return recordings;
}

// disconnect は、視聴を切る。1 回目は、通知を出さずにすぐつなぎ直すので、もう一度切る。
async function disconnect() {
  fireEvent.click(screen.getByRole('button', { name: '読んでいる' }));
  await advance(0);
  fireEvent.click(screen.getByRole('button', { name: '読んでいる' }));
  await advance(0);
  expect(screen.getByRole('button', { name: '読んでいない' })).toBeTruthy();
}

const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

// advanceSeconds は、1 秒ずつ進める。残りの秒は描くたびに次の 1 秒を待つので、まとめて進めると 1 秒しか減らない。
async function advanceSeconds(seconds: number) {
  for (let i = 0; i < seconds; i++) {
    await advance(1_000);
  }
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe('LivePlayer のつなぎ直し', () => {
  test('ログインが切れていたら、つなぎ直しをやめて理由を出す (#3031)', async () => {
    const recordings = await openLive();
    recordings.failure = new GraphQLRequestError('login required', 401, 'UNAUTHENTICATED');
    await disconnect();
    expect(recordings.failed).toBe(1);

    await advanceSeconds(70);

    expect(screen.queryByRole('button', { name: '読んでいる' })).toBeNull();
    expect(screen.getByRole('link', { name: signedOut }).getAttribute('href')).toBe('/login');
    expect(screen.queryByText(streamEnded)).toBeNull();
  });

  test('ログインが切れて止まった後も、「今すぐつなぎ直す」で再開できる (#3031)', async () => {
    const recordings = await openLive();
    recordings.failure = new GraphQLRequestError('login required', 401, 'UNAUTHENTICATED');
    await disconnect();
    expect(screen.getByRole('link', { name: signedOut })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: '今すぐつなぎ直す' }));
    await advance(10);

    expect(screen.getByRole('button', { name: '読んでいる' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: signedOut })).toBeNull();
  });

  test.each([
    { name: '理由を読めたとき', failure: null },
    {
      name: 'ログイン以外の理由で読めなかったとき',
      failure: new GraphQLRequestError('bad gateway', 502, undefined),
    },
  ])('$name は、間隔をおいてつなぎ直す', async ({ failure }) => {
    const recordings = await openLive();
    recordings.failure = failure;
    await disconnect();
    expect(screen.getByText(streamEnded)).toBeTruthy();

    await advanceSeconds(6);

    expect(screen.getByRole('button', { name: '読んでいる' })).toBeTruthy();
  });
});
