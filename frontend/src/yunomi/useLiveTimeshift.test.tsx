import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import {
  liveThresholdSeconds,
  resumeBehindMs,
  useLiveTimeshift,
  type TimeshiftMode,
} from './useLiveTimeshift';
import { loadLiveResume, saveLiveResume } from './liveResume';
import { mediaOf } from './playerMedia';
import type { Gap } from './position';

const origin = Date.parse('2026-10-29T08:00:00Z');
// buffer は、10 分前から録っているバッファ。途切れた区間はない。
const buffer = {
  from: new Date(origin - 600_000).toISOString(),
  gaps: [],
  streamUrl: '/internal/streams/timeshift/1?from=x',
  hlsUrl: '/internal/streams/timeshift/1-0',
};

function fire(video: HTMLVideoElement, type: string) {
  act(() => {
    video.dispatchEvent(new Event(type));
  });
}

beforeEach(() => {
  localStorage.clear();
  vi.useFakeTimers();
  vi.setSystemTime(origin);
  // 配信の HEAD は、流し始めた位置を返さない。位置は、指定した位置のままにする。
  vi.stubGlobal(
    'fetch',
    vi.fn(() => Promise.resolve(new Response(null, { status: 404 }))),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe('useLiveTimeshift', () => {
  test.each([
    { name: 'すぐに再開したら、ライブのまま', pausedMs: resumeBehindMs - 1000, behind: false },
    // ライブの端に近くても、止めた位置から続ける。
    {
      name: '3 秒より長く止めたら、止めた位置からバッファで続ける',
      pausedMs: resumeBehindMs + 1000,
      behind: true,
    },
    { name: '長く止めたら、止めた位置からバッファで続ける', pausedMs: 60_000, behind: true },
  ])('$name', ({ pausedMs, behind }) => {
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'convert'));
    fire(video, 'pause');
    act(() => {
      vi.advanceTimersByTime(pausedMs);
    });
    fire(video, 'play');

    expect(result.current.behind).toBe(behind);
    if (behind) {
      // 止めた時刻は、バッファの始まりから 600 秒。
      expect(result.current.position).toBeCloseTo(600, 0);
    }
  });

  test.each([
    { name: 'ライブの端から離れた位置へは、バッファへ移る', back: 60, behind: true },
    {
      name: 'ライブの端に近い位置へは、ライブのまま',
      back: liveThresholdSeconds - 1,
      behind: false,
    },
  ])('$name', ({ back, behind }) => {
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'convert'));
    act(() => {
      result.current.seekTo(result.current.edge - back);
    });

    expect(result.current.behind).toBe(behind);
  });

  test('kyusu の経路では、仮想 HLS を起点からの位置で読み直す', () => {
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls'));
    act(() => {
      result.current.seekTo(120);
    });

    expect(result.current.behind).toBe(true);
    expect(result.current.hlsStart).toBeCloseTo(120, 0);
    expect(result.current.hlsLoads).toBe(1);
    expect(result.current.frame?.hlsUrl).toBe(buffer.hlsUrl);
    // 仮想 HLS は、ブラウザの中で変換する配信を使わないので、HEAD を送らない。
    expect(fetch).not.toHaveBeenCalled();
  });

  test('バッファを再生している間に経路を替えたら、新しい経路でそれまでの位置から読み直す', () => {
    const video = document.createElement('video');
    const { result, rerender } = renderHook(
      ({ mode }) => useLiveTimeshift(buffer, mediaOf(video), mode),
      {
        initialProps: { mode: 'convert' as TimeshiftMode },
      },
    );
    act(() => {
      result.current.seekTo(120);
    });
    expect(result.current.hlsLoads).toBe(0);

    rerender({ mode: 'hls' });
    expect(result.current.behind).toBe(true);
    expect(result.current.hlsLoads).toBe(1);
    expect(result.current.hlsStart).toBeCloseTo(120, 0);
  });

  test('経路を替えてバッファを再生できなくなったら、ライブに戻ったものとして扱う', () => {
    const video = document.createElement('video');
    const { result, rerender } = renderHook(
      ({ mode }) => useLiveTimeshift(buffer, mediaOf(video), mode),
      {
        initialProps: { mode: 'convert' as TimeshiftMode },
      },
    );
    act(() => {
      result.current.seekTo(60);
    });
    expect(result.current.behind).toBe(true);

    rerender({ mode: null });
    expect(result.current.behind).toBe(false);
    expect(result.current.available).toBe(false);
  });

  // 開いたときは途切れのないバッファで、始まりから 120 秒を見ている間に、180 秒の途切れが現れる。
  const gap = {
    from: new Date(origin + 60_000).toISOString(),
    to: new Date(origin + 240_000).toISOString(),
    removedSeconds: 180,
  };
  test.each([
    { name: '見ている間に途切れが現れても', from: buffer.from, restarted: 670 },
    // 古いチャンクを破棄しても、起点は動かさない。
    {
      name: '途切れが現れた後に、古いチャンクを破棄しても',
      from: new Date(origin - 540_000).toISOString(),
      restarted: 610,
    },
    {
      name: '現れた途切れより後ろまで破棄しても',
      from: new Date(origin + 240_000).toISOString(),
      restarted: 10,
    },
  ])('$name、位置と放送時刻がずれない', ({ from, restarted }) => {
    const video = document.createElement('video');
    const { result, rerender } = renderHook(
      ({ latest }) => useLiveTimeshift(latest, mediaOf(video), 'hls'),
      { initialProps: { latest: { ...buffer, gaps: [] as Gap[] } } },
    );
    act(() => {
      result.current.seekTo(120);
    });
    // 画面の時計は、描き直すたびに次に進める時刻を決めるので、2 回に分けて進める。
    act(() => {
      vi.advanceTimersByTime(299_000);
    });
    act(() => {
      vi.advanceTimersByTime(1_000);
    });
    rerender({ latest: { ...buffer, gaps: [gap] } });
    rerender({
      latest: {
        from,
        gaps: Date.parse(gap.from) < Date.parse(from) ? [] : [gap],
        streamUrl: '/internal/streams/timeshift/1?from=y',
        hlsUrl: '/internal/streams/timeshift/1-1',
      },
    });

    // 始まりから 900 秒のうち、途切れた 180 秒は再生の時間に含まない。
    expect(result.current.edge).toBeCloseTo(720, 0);
    // 途切れの後の、始まりから 850 秒の放送時刻。
    expect(result.current.clockAt(670)).toBe(origin + 250_000);
    expect(result.current.positionAt(origin + 250_000)).toBeCloseTo(670, 0);
    // 再生している配信は読み直さない。
    expect(result.current.frame?.hlsUrl).toBe(buffer.hlsUrl);
    expect(result.current.hlsLoads).toBe(1);

    // 途切れの後へシークすると、最新のバッファを起点に、同じ放送時刻から読む。
    act(() => {
      result.current.seekTo(670);
    });
    expect(result.current.hlsStart).toBeCloseTo(restarted, 0);
    expect(result.current.clockAt(restarted)).toBe(origin + 250_000);
  });
});

describe('useLiveTimeshift の、見ていた位置の再開 (#1600)', () => {
  const service = 'U2VydmljZTox';

  test('バッファを見ている間は、見ている放送時刻を覚え、ライブに戻ったら忘れる', () => {
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));
    act(() => {
      result.current.seekTo(120);
    });
    act(() => {
      vi.advanceTimersByTime(5_000);
    });
    // バッファの始まりから 120 秒の放送時刻。
    expect(loadLiveResume(localStorage, service)).toBe(origin - 600_000 + 120_000);

    act(() => {
      result.current.goLive();
    });
    expect(loadLiveResume(localStorage, service)).toBeNull();
  });

  test('ライブの端を見ている間は、覚えない', () => {
    const video = document.createElement('video');
    renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));
    act(() => {
      vi.advanceTimersByTime(30_000);
    });

    expect(loadLiveResume(localStorage, service)).toBeNull();
  });

  test.each([
    { name: 'バッファに残っていれば、その位置から再開する', ago: 300_000, behind: true },
    // バッファの始まりより前は、もう残っていない。
    { name: 'バッファより前なら、ライブの端から始めて忘れる', ago: 900_000, behind: false },
    {
      name: 'ライブの端に近ければ、ライブの端から始めて忘れる',
      ago: (liveThresholdSeconds - 1) * 1000,
      behind: false,
    },
  ])('$name', ({ ago, behind }) => {
    saveLiveResume(localStorage, service, origin - ago, origin - 1_000);
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));

    expect(result.current.behind).toBe(behind);
    if (behind) {
      expect(result.current.hlsStart).toBeCloseTo((600_000 - ago) / 1000, 0);
      // 移れたら、続けて見ている位置を保持し直す。
      act(() => {
        vi.advanceTimersByTime(5_000);
      });
      expect(loadLiveResume(localStorage, service)).toBe(origin - ago);
    } else {
      expect(loadLiveResume(localStorage, service)).toBeNull();
    }
  });

  test('再開した後に、ほかの位置へシークしたら、移った先を覚える', () => {
    saveLiveResume(localStorage, service, origin - 300_000, origin - 1_000);
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));
    expect(result.current.behind).toBe(true);

    // 再開した位置 (バッファの始まりから 300 秒) より 15 秒以上離れた所へ移る。
    act(() => {
      result.current.seekTo(60);
    });
    act(() => {
      vi.advanceTimersByTime(5_000);
    });
    expect(loadLiveResume(localStorage, service)).toBe(origin - 600_000 + 60_000);
  });

  test('バッファを再生していても、ライブの端に近ければ、覚えずに忘れる', () => {
    saveLiveResume(localStorage, service, origin - 300_000, origin - 1_000);
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));
    expect(result.current.behind).toBe(true);
    // 再開した位置から続けて再生し、ライブの端の 1 秒手前まで追いついた。
    Object.defineProperty(video, 'currentTime', {
      get: () => (Date.now() - (origin - 600_000)) / 1000 - 1,
    });
    fire(video, 'playing');
    act(() => {
      vi.advanceTimersByTime(5_000);
    });

    expect(result.current.behind).toBe(true);
    expect(loadLiveResume(localStorage, service)).toBeNull();
  });

  test('ほかのサービスで覚えた位置では、再開しない', () => {
    saveLiveResume(localStorage, 'other', origin - 300_000, origin);
    const video = document.createElement('video');
    const { result } = renderHook(() => useLiveTimeshift(buffer, mediaOf(video), 'hls', service));

    expect(result.current.behind).toBe(false);
    expect(loadLiveResume(localStorage, 'other')).toBe(origin - 300_000);
  });
});
