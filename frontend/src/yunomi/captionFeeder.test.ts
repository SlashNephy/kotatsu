import { MPEGTSFeeder, muxDatagroup, muxIndependentPES } from 'aribb24.js';
import { afterEach, describe, expect, test } from 'vitest';

import { captionFeeder } from './captionFeeder';

type Type = 'Caption' | 'Superimpose';

const feeders: MPEGTSFeeder[] = [];

afterEach(() => {
  for (const feeder of feeders.splice(0)) {
    feeder.destroy();
  }
});

const create = (type: Type = 'Caption') => {
  const feeder = captionFeeder(MPEGTSFeeder, type);
  feeders.push(feeder);

  return feeder;
};

// management は、日本語の字幕が 1 つあることを示す字幕管理の PES。
const management = (type: Type = 'Caption', group: 0 | 1 = 0) =>
  muxIndependentPES({
    tag: type,
    data: new Uint8Array(
      muxDatagroup({
        tag: 'CaptionManagement',
        group,
        timeControlMode: 0,
        languages: [
          { lang: 0, displayMode: 0, iso_639_language_code: 'jpn', TCS: 0, format: 8, rollup: 0 },
        ],
        units: [],
      }),
    ),
  });

// statement は、画面を消してから、英数字の集合の text を書く字幕文の PES。
const statement = (text: string, type: Type = 'Caption', group: 0 | 1 = 0) =>
  muxIndependentPES({
    tag: type,
    data: new Uint8Array(
      muxDatagroup({
        tag: 'CaptionStatement',
        group,
        lang: 0,
        timeControlMode: 0,
        // 0x0c は画面の消去、0x0e は G1 (英数字) の呼び出し。
        units: [
          {
            tag: 'Statement',
            data: new Uint8Array([0x0c, 0x0e, ...new TextEncoder().encode(text)]),
          },
        ],
      }),
    ),
  });

// textAt は、時刻 time に出ている字幕の文を返す。aribb24.js は字幕を非同期に読むので、読み終えるのを待ってから取得し直す。
const textAt = async (feeder: MPEGTSFeeder, time: number) => {
  feeder.content(time);
  await new Promise((resolve) => setTimeout(resolve, 10));

  return (feeder.content(time)?.data ?? [])
    .map((token) => (token.tag === 'Character' ? token.character : ''))
    .join('')
    .normalize('NFKC');
};

describe('captionFeeder', () => {
  test('字幕管理より先に始まった字幕も、字幕管理が届いたら出す', async () => {
    const feeder = create();
    expect(await textAt(feeder, 0)).toBe('');
    feeder.feedB24(statement('one'), 1);
    feeder.feedB24(statement('two'), 3);
    feeder.feedB24(management(), 5);

    expect(await textAt(feeder, 2)).toBe('one');
    expect(await textAt(feeder, 4)).toBe('two');
    // 同じグループの字幕管理では、画面を消さない。
    expect(await textAt(feeder, 6)).toBe('two');
  });

  test('バッファの中でシークした後も、次の字幕管理を待たずに字幕を出す', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(management(), 1);
    feeder.feedB24(statement('one'), 2);
    feeder.feedB24(statement('two'), 4);
    feeder.feedB24(management(), 10);
    expect(await textAt(feeder, 5)).toBe('two');

    feeder.onSeeking();
    await textAt(feeder, 3);
    expect(await textAt(feeder, 4.5)).toBe('two');
  });

  test('字幕管理のグループが変わったら、画面を消す', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(management(), 1);
    feeder.feedB24(statement('one'), 2);
    feeder.feedB24(management('Caption', 1), 4);
    feeder.feedB24(statement('two', 'Caption', 1), 6);

    expect(await textAt(feeder, 3)).toBe('one');
    expect(await textAt(feeder, 5)).toBe('');
    expect(await textAt(feeder, 7)).toBe('two');
  });

  test('字幕と文字スーパーの字幕管理を混ぜない', async () => {
    const feeder = create('Superimpose');
    await textAt(feeder, 0);
    feeder.feedB24(management('Caption'), 1);
    feeder.feedB24(statement('caption'), 1);
    feeder.feedB24(statement('news', 'Superimpose'), 2);
    expect(await textAt(feeder, 3)).toBe('');

    feeder.feedB24(management('Superimpose'), 4);
    expect(await textAt(feeder, 5)).toBe('news');
  });

  test('読み直したら、前の字幕と字幕管理を使わない', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(statement('old'), 1);
    feeder.clear();
    await textAt(feeder, 0);
    feeder.feedB24(management(), 2);

    expect(await textAt(feeder, 3)).toBe('');
  });

  test('空の PES と、途中で切れた PES は破棄する', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(new ArrayBuffer(0), 1);
    feeder.feedB24(new Uint8Array([0x80, 0xff]), 1);
    feeder.feedB24(statement('one'), 2);
    feeder.feedB24(management(), 3);

    expect(await textAt(feeder, 4)).toBe('one');
  });
});
