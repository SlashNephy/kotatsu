import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

import {
  resetDecodeAbandonedForTest,
  resetDecodeCapForTest,
  resetNetworkCapForTest,
} from './autoQuality';
import type { Capabilities, Preset, Transcoding } from './route';
import { usePlaybackRoute } from './usePlaybackRoute';

const capabilities = vi.hoisted(() => ({
  value: { convert: true, hls: true, hevc: true, hevcUhd: false, decode: true } as Capabilities,
}));
vi.mock('./capabilities', () => ({ detectCapabilities: () => capabilities.value }));

const presets: Preset[] = [
  { name: '1080p', codec: 'H264', passthrough: false },
  { name: '720p', codec: 'H264', passthrough: false },
  { name: '540p', codec: 'H264', passthrough: false },
  { name: '360p', codec: 'H264', passthrough: false },
];
const transcoding: Transcoding = { available: true, presets };

beforeEach(() => {
  localStorage.clear();
  resetDecodeCapForTest();
  resetNetworkCapForTest();
  resetDecodeAbandonedForTest();
  capabilities.value = { convert: true, hls: true, hevc: true, hevcUhd: false, decode: true };
});
afterEach(() => {
  localStorage.clear();
});

describe('「自動」でブラウザの中でデコードする経路を選ぶ (#2164)', () => {
  test('デコードできる端末では、デコードの経路で始める', () => {
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.route).toEqual({ kind: 'decode' });
    expect(result.current.quality).toBe('auto');
    expect(result.current.automatic).toBe(true);
  });

  test('デコードできない端末では、ブラウザの中での変換で始める', () => {
    capabilities.value = { ...capabilities.value, decode: false };
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.route).toEqual({ kind: 'convert' });
  });

  test('デコードが間に合わなければ、変換の経路へ移し、その画面ではデコードを選ばせない', () => {
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    act(() => {
      expect(result.current.abandonDecode()).toBe(true);
    });

    expect(result.current.route).toEqual({ kind: 'convert' });
    expect(result.current.choices).not.toContain('decoded');
    expect(result.current.automatic).toBe(true);
  });

  test('デコードをやめたら、選局し直した画面でもデコードで始めない', () => {
    const first = renderHook(() => usePlaybackRoute(transcoding, 'HD'));
    act(() => {
      first.result.current.abandonDecode();
    });
    first.unmount();

    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.route).toEqual({ kind: 'convert' });
    expect(result.current.choices).not.toContain('decoded');
  });

  test('移す先の経路が無ければ、デコードをやめない', () => {
    capabilities.value = { convert: false, hls: true, hevc: false, hevcUhd: false, decode: true };
    const { result } = renderHook(() => usePlaybackRoute({ available: false, presets: [] }, 'HD'));

    act(() => {
      expect(result.current.abandonDecode()).toBe(false);
    });

    expect(result.current.route).toEqual({ kind: 'decode' });
  });

  test('手で変換を選んでいれば、段階のテーブルのオリジナルも変換にする', () => {
    localStorage.setItem('kotatsu.player.quality', 'original');
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.networkLadder[0]?.name).toBe('original');
    expect(result.current.lowerAvailable).toBe(true);
  });

  test('回線のために下げてから上げ戻すと、デコードの経路に戻る', () => {
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.networkLadder.map((step) => step.name)).toEqual([
      'decoded',
      '1080p',
      '720p',
      '540p',
      '360p',
    ]);
    act(() => result.current.setNetworkStep('540p'));
    expect(result.current.route).toEqual({ kind: 'kyusu', preset: '540p' });

    act(() => result.current.setNetworkStep('decoded'));
    expect(result.current.route).toEqual({ kind: 'decode' });
  });

  test('手で変換を選んでいれば、変換を使う', () => {
    localStorage.setItem('kotatsu.player.quality', 'original');
    const { result } = renderHook(() => usePlaybackRoute(transcoding, 'HD'));

    expect(result.current.route).toEqual({ kind: 'convert' });
    expect(result.current.automatic).toBe(false);
  });
});

describe('BS4K の番組で、ブラウザの中で詰め替える経路を選ぶ', () => {
  const uhd: Transcoding = {
    available: true,
    presets: [
      ...presets,
      { name: 'source', codec: 'HEVC', passthrough: true, videoBitrate: 30_000 },
    ],
  };
  beforeEach(() => {
    capabilities.value = { ...capabilities.value, hevcUhd: true };
  });

  test('「自動」で詰め替えを選び、回線の段階の一番上にも置く', () => {
    const { result } = renderHook(() => usePlaybackRoute(uhd, 'UHD'));

    expect(result.current.route).toEqual({ kind: 'remux' });
    expect(result.current.quality).toBe('auto');
    expect(result.current.networkLadder[0]).toEqual({ name: 'remuxed', bitrate: 30_128_000 });
    expect(result.current.networkLadder.map(({ name }) => name)).not.toContain('source');
  });

  test('回線のために下げてから上げ戻すと、詰め替えに戻る', () => {
    const { result } = renderHook(() => usePlaybackRoute(uhd, 'UHD'));

    act(() => result.current.setNetworkStep('720p'));
    expect(result.current.route).toEqual({ kind: 'kyusu', preset: '720p' });
    act(() => result.current.setNetworkStep('remuxed'));
    expect(result.current.route).toEqual({ kind: 'remux' });
  });

  test('詰め替えをやめたら、手で選んでいても、kyusu の映像を変換しない画質に移す', () => {
    localStorage.setItem('kotatsu.player.quality', 'remuxed');
    const { result } = renderHook(() => usePlaybackRoute(uhd, 'UHD'));

    act(() => {
      expect(result.current.abandonRemux()).toBe(true);
    });
    expect(result.current.route).toEqual({ kind: 'kyusu', preset: 'source' });
    expect(result.current.choices).not.toContain('remuxed');
  });

  test('kyusu がなければ、詰め替えをやめない', () => {
    const { result } = renderHook(() => usePlaybackRoute({ available: false, presets: [] }, 'UHD'));

    act(() => {
      expect(result.current.abandonRemux()).toBe(false);
    });
    expect(result.current.route).toEqual({ kind: 'remux' });
  });

  test('端末の処理が追いつかなければ、kyusu の 1080p に下げる', () => {
    const { result } = renderHook(() => usePlaybackRoute(uhd, 'UHD'));

    act(() => {
      expect(result.current.stepDownForDecode()).toBe('1080p');
    });
    expect(result.current.route).toEqual({ kind: 'kyusu', preset: '1080p' });
  });

  test('kyusu がなければ、詰め替えだけを使い、下げる段階を出さない', () => {
    const { result } = renderHook(() => usePlaybackRoute({ available: false, presets: [] }, 'UHD'));

    expect(result.current.route).toEqual({ kind: 'remux' });
    act(() => {
      expect(result.current.stepDownForDecode()).toBeNull();
    });
  });
});
