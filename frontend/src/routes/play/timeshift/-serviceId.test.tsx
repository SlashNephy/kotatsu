import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import { createDemoEnvironment, createFailingEnvironment, renderRoute } from '../../../test/route';
import { Route } from './$serviceId';

// TsPlayer は jsdom で動かないので、映像と操作バーだけを描く部品に置き換える。
// 読み込む URL は、読み直したかを見るため、video の data-url に出す。
vi.mock('../../../yunomi/TsPlayer', () => ({
  TsPlayer: ({ controls, url }: { controls: ReactNode; url: string | null }) => (
    <>
      <video data-testid="video" data-url={url ?? ''}>
        {/* 字幕のトラックを持たない映像は、jsx-a11y の media-has-caption に当たるので、空のトラックを置く。 */}
        <track kind="captions" />
      </video>
      {controls}
    </>
  ),
}));

// device は、テストごとに変える端末の能力。decode は、この端末でデコードする経路を使えるか。
const device = vi.hoisted(() => ({ decode: false }));

// jsdom には MediaSource がないので、ブラウザの中で変換できる端末として振る舞う。
vi.mock('../../../yunomi/capabilities', () => ({
  detectCapabilities: () => ({
    convert: true,
    hls: true,
    hevc: true,
    hevcUhd: false,
    decode: device.decode,
  }),
}));
// この端末でデコードするプレイヤーは、CM を飛ぶ間の蓋を出し入れする口を受け取ったかだけを示す。
vi.mock('../../../yunomi/DecodePlayer', () => ({
  DecodePlayer: ({ coverRef }: { coverRef?: unknown }) => (
    <p>{coverRef === undefined ? '蓋を受け取っていない' : '蓋を受け取った'}</p>
  ),
}));

afterEach(() => {
  device.decode = false;
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const startAt = '2026-11-11T00:00:00+09:00';

describe('timeshift PlayPage', () => {
  test('右の枠に、録画の再生にある番組表の見出しを出さない', async () => {
    const environment = createDemoEnvironment({
      timeshiftProgram: () => ({
        name: '番組',
        startAt,
        endAt: '2026-11-11T01:00:00+09:00',
        playableFrom: startAt,
        gaps: [],
        streamUrl: '/stream.m2ts',
        hlsUrl: '/stream.m3u8',
        service: { id: 'Service:1', name: 'サービス', logoUrl: null, videoFormat: 'HD' },
      }),
    });
    await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}`,
      environment,
    );

    await screen.findByRole('radiogroup', { name: '右側に出す一覧' });
    expect(screen.queryByRole('radio', { name: '番組表' })).toBeNull();
  });

  test('この端末でデコードする経路にも、CM を飛ぶ間の蓋を出させる (#1512)', async () => {
    device.decode = true;
    const environment = createDemoEnvironment({
      timeshiftProgram: () => ({
        name: '番組',
        startAt,
        endAt: '2026-11-11T01:00:00+09:00',
        playableFrom: startAt,
        gaps: [],
        streamUrl: '/stream.m2ts',
        hlsUrl: '/stream.m3u8',
        service: { id: 'Service:1', name: 'サービス', logoUrl: null, videoFormat: 'HD' },
      }),
    });
    await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}`,
      environment,
    );

    expect(await screen.findByText('蓋を受け取った')).toBeTruthy();
  });

  test('スリープタイマーの時間が来たら、プレイヤーを閉じてライブ視聴の画面へ戻る (#1426)', async () => {
    const environment = createDemoEnvironment({
      timeshiftProgram: () => ({
        name: '番組',
        startAt,
        endAt: '2026-11-11T01:00:00+09:00',
        playableFrom: startAt,
        gaps: [],
        streamUrl: '/stream.m2ts',
        hlsUrl: '/stream.m3u8',
        service: { id: 'Service:1', name: 'サービス', logoUrl: null, videoFormat: 'HD' },
      }),
    });
    const { router } = await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}`,
      environment,
    );
    await screen.findByRole('button', { name: '設定' });
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });

    fireEvent.click(screen.getByRole('button', { name: '設定' }));
    fireEvent.click(await screen.findByRole('combobox', { name: 'スリープタイマー' }));
    fireEvent.click(await screen.findByRole('option', { name: '15 分後に止める' }));
    await act(() => vi.advanceTimersByTimeAsync(15 * 60_000 + 1_000));

    expect(router.state.location.pathname).toBe('/play/live/Service%3A1');
  });

  test('放送中の読み直しで再生できる範囲の始まりが後ろへ動いても、起点を変えずに読み続ける (#2392)', async () => {
    const now = Date.parse('2026-11-11T00:40:00+09:00');
    // 2 回目からは、番組の先頭のチャンクを破棄した後の応答を返す。
    let loads = 0;
    const environment = createDemoEnvironment(
      {
        timeshiftProgram: () => {
          loads += 1;
          const from = loads === 1 ? startAt : '2026-11-11T00:05:00+09:00';

          return {
            name: '番組',
            startAt,
            endAt: null,
            playableFrom: from,
            gaps: [],
            streamUrl: `/stream?from=${encodeURIComponent(from)}`,
            hlsUrl: '/stream.m3u8',
            service: { id: 'Service:1', name: 'サービス', logoUrl: null, videoFormat: 'HD' },
          };
        },
      },
      { now },
    );
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now });
    await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      // 番組の始まりから 20 分の位置から見る。
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}&t=1200`,
      environment,
    );
    const video = await screen.findByTestId('video');
    const before = video.dataset.url;
    expect(before).toContain(`from=${encodeURIComponent(startAt)}`);
    expect(before).toContain('start=1200.0');
    // 再生位置のつまみ (role=slider) には、名前を付けている (#2535)。
    const seekMax = () =>
      Number(screen.getByRole('slider', { name: '再生位置' }).getAttribute('aria-valuemax'));

    await act(() => vi.advanceTimersByTimeAsync(30_000 + 1_000));

    expect(loads).toBeGreaterThan(1);
    expect(screen.getByTestId('video').dataset.url).toBe(before);
    // シークバーは、開いたときの起点 (00:00) から今 (00:40 より後) まで。起点を動かすと、破棄した 5 分だけ縮む。
    expect(seekMax()).toBeGreaterThanOrEqual(40 * 60);
  });

  test('放送中の読み直しで、途切れより後ろまで破棄しても、破棄した途切れを再生の時間に含めない (#3448)', async () => {
    const now = Date.parse('2026-11-11T00:40:00+09:00');
    const pruned = {
      from: '2026-11-11T00:05:00+09:00',
      to: '2026-11-11T00:10:00+09:00',
      removedSeconds: 300,
    };
    const remaining = {
      from: '2026-11-11T00:20:00+09:00',
      to: '2026-11-11T00:22:00+09:00',
      removedSeconds: 120,
    };
    // 2 回目からは、1 つ目の途切れの後のチャンクまで破棄した後の応答を返す。
    let loads = 0;
    const environment = createDemoEnvironment(
      {
        timeshiftProgram: () => {
          loads += 1;

          return {
            name: '番組',
            startAt,
            endAt: null,
            playableFrom: loads === 1 ? startAt : '2026-11-11T00:15:00+09:00',
            gaps: loads === 1 ? [pruned, remaining] : [remaining],
            streamUrl: '/stream',
            hlsUrl: '/stream.m3u8',
            service: { id: 'Service:1', name: 'サービス', logoUrl: null, videoFormat: 'HD' },
          };
        },
      },
      { now },
    );
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'], now });
    await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}`,
      environment,
    );
    await screen.findByTestId('video');
    const seekMax = () =>
      Number(screen.getByRole('slider', { name: '再生位置' }).getAttribute('aria-valuemax'));
    // 40 分から、途切れた 5 分と 2 分を除く。
    expect(Math.abs(seekMax() - 33 * 60)).toBeLessThanOrEqual(2);

    await act(() => vi.advanceTimersByTimeAsync(30_000 + 1_000));

    expect(loads).toBeGreaterThan(1);
    // 読み直した後も 7 分を除いたままで、伸びるのは過ぎた 31 秒までにとどまる。破棄した 5 分を数えると 38 分になる。
    expect(seekMax()).toBeGreaterThanOrEqual(33 * 60 - 2);
    expect(seekMax()).toBeLessThanOrEqual(33 * 60 + 33);
  });

  test('エラーの後に同じサービスの別の番組へ移ると、エラーの表示を消して読み直す (#1453)', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    // 1 つ目の番組は読み込みに失敗する。2 つ目の番組は、応答を返さず読み込み中のままにする。
    const nextStartAt = '2026-11-11T01:00:00+09:00';
    const { environment, requested } = createFailingEnvironment(startAt);
    const { router } = await renderRoute(
      Route,
      '/play/timeshift/$serviceId',
      `/play/timeshift/Service:1?program=${encodeURIComponent(startAt)}`,
      environment,
    );
    const loadError = '読み込めませんでした。時間をおいてやり直してください。';
    expect(await screen.findByText(loadError)).toBeTruthy();

    await act(() =>
      router.navigate({
        to: '/play/timeshift/$serviceId',
        params: { serviceId: 'Service:1' },
        search: { program: nextStartAt },
      }),
    );

    expect(screen.queryByText(loadError)).toBeNull();
    expect(requested.some((variables) => variables.includes(nextStartAt))).toBe(true);
  });
});
