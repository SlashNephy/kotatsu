import { readFileSync } from 'node:fs';
import { join } from 'node:path';

import { beforeAll, describe, expect, test } from 'vitest';

import { livePlaylist, recordingPlaylist, segment } from '../../demo/stream-hls.js';
import { clockHz, indexStream, packetSize, type StreamIndex } from '../../demo/stream-loop.js';

// period は、4K の映像の長さ (64.064 秒、90 kHz の単位)。scripts/build-demo-stream.sh で作る長さ。
const period = 64.064 * clockHz;
// segmentSeconds は、セグメントの長さ。59.94 fps の 120 フレーム。
const segmentSeconds = 2.002;
const videoPID = 0x100;

// entries は、プレイリストのセグメントの番号と長さを読む。
function entries(playlist: string): { number: number; seconds: number }[] {
  return [...playlist.matchAll(/#EXTINF:([\d.]+),\nsegment(\d+)\.ts\n/g)].map((match) => ({
    seconds: Number(match[1]),
    number: Number(match[2]),
  }));
}

// videoFrames は、TS の映像の PES の PTS と、I フレームのマークの有無を、届く順に読む。
function videoFrames(bytes: Uint8Array): { pts: number; key: boolean }[] {
  const frames: { pts: number; key: boolean }[] = [];
  for (let at = 0; at < bytes.length; at += packetSize) {
    const pid = ((bytes[at + 1]! & 0x1f) << 8) | bytes[at + 2]!;
    if (pid !== videoPID || (bytes[at + 1]! & 0x40) === 0) {
      continue;
    }
    const adaptation = (bytes[at + 3]! & 0x20) !== 0 ? bytes[at + 4]! + 1 : 0;
    const pes = at + 4 + adaptation;
    frames.push({
      key: adaptation > 1 && (bytes[at + 5]! & 0x40) !== 0,
      pts:
        ((bytes[pes + 9]! >> 1) & 0x07) * 2 ** 30 +
        bytes[pes + 10]! * 2 ** 22 +
        (bytes[pes + 11]! >> 1) * 2 ** 15 +
        bytes[pes + 12]! * 2 ** 7 +
        (bytes[pes + 13]! >> 1),
    });
  }

  return frames;
}

describe('stream-hls', () => {
  let index: StreamIndex;
  beforeAll(() => {
    index = indexStream(
      new Uint8Array(readFileSync(join(process.cwd(), 'demo/stream-uhd.m2ts'))),
      Math.round(period),
    );
  });

  test('lists only the segments that have already been broadcast, and moves on with the clock', () => {
    const now = Date.parse('2026-12-24T12:00:00Z');
    const first = livePlaylist(index, now);
    const listed = entries(first);

    expect(first).toContain(`#EXT-X-MEDIA-SEQUENCE:${listed[0]!.number}\n`);
    expect(first).not.toContain('#EXT-X-ENDLIST');
    expect(listed.map((entry) => entry.number)).toEqual(
      listed.map((_, i) => listed[0]!.number + i),
    );
    const end = (listed.at(-1)!.number + 1) * segmentSeconds * 1000;
    expect(end).toBeLessThanOrEqual(now);
    expect(end).toBeGreaterThan(now - segmentSeconds * 1000);
    expect(entries(livePlaylist(index, now + segmentSeconds * 1000))[0]!.number).toBe(
      listed[0]!.number + 1,
    );
  });

  test.each([
    { name: '30 minutes', seconds: 1800, want: 899 },
    { name: 'exactly one segment', seconds: 2.002, want: 1 },
    { name: 'exactly two segments', seconds: 4.004, want: 2 },
    { name: 'exactly one loop', seconds: 64.064, want: 32 },
    { name: 'shorter than a segment', seconds: 1, want: 1 },
    { name: 'empty', seconds: 0, want: 1 },
  ])('lists the segments of a recording: $name', ({ seconds, want }) => {
    const playlist = recordingPlaylist(index, seconds);
    const listed = entries(playlist);

    expect(playlist.endsWith('#EXT-X-ENDLIST\n')).toBe(true);
    expect(listed[0]).toEqual({ number: 0, seconds: segmentSeconds });
    expect(listed).toHaveLength(want);
  });

  test('returns segments that start from a key frame and continue across the loops', () => {
    const perLoop = Math.round(period / clockHz / segmentSeconds);
    // 1 回目の終わりの 2 つと、2 回目の始めの 2 つ。
    const segments = [-2, -1, 0, 1].map((offset) => videoFrames(segment(index, perLoop + offset)));

    for (const frames of segments) {
      expect(frames).toHaveLength(120);
      expect(frames.map((frame) => frame.key)).toEqual(frames.map((_, i) => i === 0));
    }
    // 59.94 fps の 1 フレームは 1501.5 なので、1501 か 1502 ずつ進む。
    const pts = segments
      .flat()
      .map((frame) => frame.pts)
      .toSorted((a, b) => a - b);
    const steps = pts.slice(1).map((value, i) => value - pts[i]!);
    expect(steps.every((step) => step === 1501 || step === 1502)).toBe(true);
  });

  test('returns the segments that the live playlist lists now', () => {
    for (const { number } of entries(livePlaylist(index, Date.parse('2026-12-24T12:00:00Z')))) {
      const frames = videoFrames(segment(index, number));
      expect(frames).toHaveLength(120);
      expect(frames[0]!.key).toBe(true);
    }
  });
});
