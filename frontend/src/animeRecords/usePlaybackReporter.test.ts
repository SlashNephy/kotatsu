import { renderHook } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';

import type { PlayerMedia } from '../yunomi/playerMedia';
import usePlaybackReporterMutation from './__generated__/usePlaybackReporterMutation.graphql';
import { PlaybackTracker, usePlaybackReporter } from './usePlaybackReporter';

vi.mock('react-relay', () => ({
  graphql: () => ({}),
  useMutation: () => [() => {}, false],
}));

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// play は、壁の時計で start から seconds 秒、放送の時刻 at から等速で再生したことを、1 秒ごとに記録する。
function play(tracker: PlaybackTracker, start: number, at: number, media: number, seconds: number) {
  for (let i = 0; i <= seconds; i++) {
    tracker.sample(start + i * 1000, at + i * 1000, media + i, true, 1);
  }
}

describe('PlaybackTracker', () => {
  test('再生した区間を、放送の時刻で集める', () => {
    const tracker = new PlaybackTracker();
    play(tracker, 0, 1_000_000, 0, 10);
    expect(tracker.pending().intervals).toEqual([{ from: 1_000_000, to: 1_010_000 }]);
  });

  test('一時停止している間は数えない', () => {
    const tracker = new PlaybackTracker();
    play(tracker, 0, 1_000_000, 0, 5);
    // 止めている間は、映像の時刻も放送の時刻も進まない。
    for (let i = 1; i <= 30; i++) {
      tracker.sample(5_000 + i * 1000, 1_005_000, 5, false, 1);
    }
    play(tracker, 35_000, 1_005_000, 5, 5);
    const total = tracker
      .pending()
      .intervals.reduce((sum, interval) => sum + interval.to - interval.from, 0);
    expect(total).toBe(10_000);
  });

  test('最後までシークしただけでは数えない', () => {
    const tracker = new PlaybackTracker();
    play(tracker, 0, 1_000_000, 0, 3);
    // 25 分先へシークした。放送の時刻が、壁の時計より大きく進む。
    tracker.sample(4_000, 2_500_000, 1500, true, 1);
    tracker.sample(5_000, 2_501_000, 1501, true, 1);
    // 飛んだ 25 分は数えず、シークした後に再生した 1 秒だけを足す。
    expect(tracker.pending().intervals).toEqual([
      { from: 1_000_000, to: 1_003_000 },
      { from: 2_500_000, to: 2_501_000 },
    ]);
  });

  test('映像が進まない (読み込みを待っている) 間は数えない', () => {
    const tracker = new PlaybackTracker();
    for (let i = 0; i <= 10; i++) {
      // ライブでは壁の時計の時刻を出しているが、映像は止まったまま。
      tracker.sample(i * 1000, 1_000_000 + i * 1000, 3, true, 1);
    }
    expect(tracker.pending().intervals).toEqual([]);
  });

  test('2 倍速では、放送の時刻で 2 倍の区間を数える', () => {
    const tracker = new PlaybackTracker();
    for (let i = 0; i <= 5; i++) {
      tracker.sample(i * 1000, 1_000_000 + i * 2000, i * 2, true, 2);
    }
    expect(tracker.pending().intervals).toEqual([{ from: 1_000_000, to: 1_010_000 }]);
  });

  test('送り届けた閉じた区間は捨て、続いている区間は残す', () => {
    const tracker = new PlaybackTracker();
    play(tracker, 0, 1_000_000, 0, 3);
    tracker.sample(4_000, 2_000_000, 100, true, 1);
    play(tracker, 4_000, 2_000_000, 100, 3);
    const { intervals, closed } = tracker.pending();
    expect(intervals).toHaveLength(2);
    expect(closed).toBe(1);
    tracker.acknowledge(closed);
    expect(tracker.pending().intervals).toEqual([{ from: 2_000_000, to: 2_003_000 }]);
  });

  test('送っている間に上限を超えて古い区間を捨てても、送っていない区間は捨てない (#1418)', () => {
    const tracker = new PlaybackTracker();
    // 届かない間に、上限の 50 区間まで保持する。区間は 10 秒ごとに 3 秒ずつ再生し、間をシークで切る。
    const interval = (n: number) => {
      tracker.sample(n * 10_000, n * 100_000, n * 100, true, 1);
      play(tracker, n * 10_000, n * 100_000, n * 100, 3);
    };
    for (let n = 0; n < 50; n++) {
      interval(n);
    }
    interval(50);
    // ここで、閉じた 50 区間と、続いている 1 区間を送り始める。
    const sent = tracker.pending();
    expect(sent.intervals).toHaveLength(51);
    // 送っている間に 2 区間が閉じ、上限を超えた古い 2 区間を破棄する。
    interval(51);
    interval(52);

    tracker.acknowledge(sent.closed);

    // 送っていない、送り始めた後に閉じた区間は残る。
    expect(tracker.pending().intervals.map((item) => item.from)).toEqual([
      5_000_000, 5_100_000, 5_200_000,
    ]);
  });
});

describe('usePlaybackReporter', () => {
  test.each([
    {
      name: '録画',
      target: { recordingId: 'rec' },
      ids: { serviceId: null, recordingId: 'rec', libraryFileId: null },
    },
    {
      name: 'ライブラリのファイル (#2930)',
      target: { libraryFileId: 'file' },
      ids: { serviceId: null, recordingId: null, libraryFileId: 'file' },
    },
  ])('タブを閉じるときは、まだ送っていない区間を keepalive で送る ($name)', ({ target, ids }) => {
    vi.useFakeTimers();
    const fetch = vi.fn(() => Promise.resolve(new Response('{}')));
    vi.stubGlobal('fetch', fetch);
    const start = Date.parse('2026-12-01T12:00:00Z');
    vi.setSystemTime(start);
    // 等速で再生している <video> の代わり。映像の時刻は、壁の時計と同じだけ進む。
    const media = {
      get currentTime() {
        return (Date.now() - start) / 1000;
      },
      paused: false,
      seeking: false,
      playbackRate: 1,
    } as unknown as PlayerMedia;
    const { unmount } = renderHook(() => usePlaybackReporter(target, media, () => Date.now()));

    vi.advanceTimersByTime(5_000);
    window.dispatchEvent(new Event('pagehide'));

    expect(fetch).toHaveBeenCalledTimes(1);
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.keepalive).toBe(true);
    expect(JSON.parse(init.body as string)).toEqual({
      documentId: usePlaybackReporterMutation.params.id,
      variables: {
        anime: true,
        drama: true,
        ...ids,
        intervals: [{ from: '2026-12-01T12:00:01.000Z', to: '2026-12-01T12:00:05.000Z' }],
      },
    });
    // 次のケースのタブを閉じる操作で、このフックが送らないよう、外す。
    unmount();
  });
});
