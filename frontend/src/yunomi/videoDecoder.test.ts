import { expect, test } from 'vitest';

import { loadVideoDecoder } from './videoDecoder';

const storing = (value: string | null) => ({ getItem: () => value });

test.each([
  { name: '保存していなければ、独自のデコーダを使う', storage: storing(null), want: 'builtin' },
  { name: 'FFmpeg を選んでいれば、FFmpeg を使う', storage: storing('ffmpeg'), want: 'ffmpeg' },
  { name: '知らない値なら、独自のデコーダを使う', storage: storing('vlc'), want: 'builtin' },
  {
    name: '読めなければ、独自のデコーダを使う',
    storage: {
      getItem: () => {
        throw new Error('denied');
      },
    },
    want: 'builtin',
  },
])('$name', ({ storage, want }) => {
  expect(loadVideoDecoder(storage)).toBe(want);
});
