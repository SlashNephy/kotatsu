import { describe, expect, test } from 'vitest';

import { detectCapabilities, isDesktop, prefersManagedMediaSource } from './capabilities';

// source は、指定したコーデックだけを再生できる MediaSource の代わり。
const source = (...codecs: string[]) => ({
  isTypeSupported: (type: string) => codecs.some((codec) => type.includes(codec)),
});

const windowsChrome =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36';
const macSafari =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15';
const iphoneSafari =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1';

describe('detectCapabilities', () => {
  test.each([
    {
      name: 'PC のブラウザは、MediaSource で変換もトランスコードも使える',
      scope: {
        MediaSource: source('avc1', 'hvc1'),
        navigator: { userAgent: windowsChrome, maxTouchPoints: 0 },
      },
      want: {
        convert: true,
        hls: true,
        hevc: true,
        hevcUhd: true,
        decode: false,
        desktop: true,
      },
    },
    {
      name: 'iPhone は ManagedMediaSource しかないが、変換もトランスコードも使える (#1256)',
      scope: {
        ManagedMediaSource: source('avc1', 'hvc1'),
        navigator: { userAgent: iphoneSafari, maxTouchPoints: 5 },
      },
      want: {
        convert: true,
        hls: true,
        hevc: true,
        hevcUhd: true,
        decode: false,
        desktop: false,
      },
    },
    {
      name: 'HEVC を再生できないブラウザ',
      scope: { MediaSource: source('avc1') },
      want: {
        convert: true,
        hls: true,
        hevc: false,
        hevcUhd: false,
        decode: false,
        desktop: false,
      },
    },
    {
      name: 'MediaSource のないブラウザ',
      scope: {},
      want: {
        convert: false,
        hls: false,
        hevc: false,
        hevcUhd: false,
        decode: false,
        desktop: false,
      },
    },
    {
      // Linux の Chrome などは、HEVC の 1080p の 8 ビットは復号できても、BS4K の 2160p の 10 ビットは復号できないことがある。
      name: 'BS4K の映像を復号できないブラウザ',
      scope: { MediaSource: source('avc1', 'hvc1.1.') },
      want: {
        convert: true,
        hls: true,
        hevc: true,
        hevcUhd: false,
        decode: false,
        desktop: false,
      },
    },
  ])('$name', ({ scope, want }) => {
    expect(detectCapabilities(scope as unknown as typeof globalThis)).toEqual(want);
  });
});

describe('ブラウザの中でデコードする経路 (#1516) を使えるか', () => {
  // decodeScope は、WASM の SIMD、OffscreenCanvas、AudioContext、WebGL2 の有無を決めた端末の代わり。
  const decodeScope = ({ simd = true, webgl2 = true, offscreen = true } = {}) => ({
    WebAssembly: { validate: () => simd },
    // GPU のない端末と、OffscreenCanvas では 2D しか使えない端末では、WebGL2 を拒否する。
    OffscreenCanvas: class {
      getContext() {
        return webgl2 ? { getExtension: () => null } : null;
      }
    },
    AudioContext: Object.assign(function AudioContext() {}, {
      prototype: { getOutputTimestamp: () => ({}) },
    }),
    document: {
      createElement: () => ({
        transferControlToOffscreen: offscreen ? () => ({}) : undefined,
        // ページの canvas では、WebGL2 を使える。
        getContext: () => ({ getExtension: () => null }),
      }),
    },
  });

  test.each([
    { name: 'すべてそろえば使える', scope: decodeScope(), want: true },
    { name: 'WASM の SIMD がなければ使えない', scope: decodeScope({ simd: false }), want: false },
    {
      name: 'worker の canvas に GPU で描けなければ使えない',
      scope: decodeScope({ webgl2: false }),
      want: false,
    },
    {
      name: 'canvas を worker へ渡せなければ使えない',
      scope: decodeScope({ offscreen: false }),
      want: false,
    },
  ])('$name', ({ scope, want }) => {
    expect(detectCapabilities(scope as unknown as typeof globalThis).decode).toBe(want);
  });
});

describe('端末が PC かどうか', () => {
  test.each([
    { name: 'Windows の Chrome', ua: windowsChrome, touch: 0, mobile: false, want: true },
    {
      name: 'タッチできる Windows の PC',
      ua: windowsChrome,
      touch: 10,
      mobile: false,
      want: true,
    },
    { name: 'Mac の Safari', ua: macSafari, touch: 0, mobile: undefined, want: true },
    {
      name: 'Linux の Firefox',
      ua: 'Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0',
      touch: 0,
      mobile: undefined,
      want: true,
    },
    { name: 'iPhone の Safari', ua: iphoneSafari, touch: 5, mobile: undefined, want: false },
    {
      name: 'Mac の User-Agent を名乗る iPad',
      ua: macSafari,
      touch: 5,
      mobile: undefined,
      want: false,
    },
    {
      name: 'Android のスマートフォンの Chrome',
      ua: 'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36',
      touch: 5,
      mobile: true,
      want: false,
    },
    {
      name: 'Android のタブレットの Chrome は、mobile が false',
      ua: 'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36',
      touch: 5,
      mobile: false,
      want: false,
    },
    {
      name: 'PC の User-Agent を名乗っても、mobile が true のスマートフォン',
      ua: windowsChrome,
      touch: 5,
      mobile: true,
      want: false,
    },
  ])('$name', ({ ua, touch, mobile, want }) => {
    expect(
      isDesktop({
        userAgent: ua,
        maxTouchPoints: touch,
        userAgentData: mobile === undefined ? undefined : { mobile },
      }),
    ).toBe(want);
  });
});

describe('prefersManagedMediaSource', () => {
  test.each([
    {
      name: 'ManagedMediaSource しかない端末 (iPhone) では使う',
      scope: { ManagedMediaSource: source() },
      want: true,
    },
    {
      name: 'MediaSource のある端末では使わない',
      scope: { MediaSource: source(), ManagedMediaSource: source() },
      want: false,
    },
    { name: 'どちらもない端末では使わない', scope: {}, want: false },
  ])('$name', ({ scope, want }) => {
    expect(prefersManagedMediaSource(scope as unknown as typeof globalThis)).toBe(want);
  });
});
