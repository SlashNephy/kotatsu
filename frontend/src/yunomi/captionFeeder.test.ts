import * as library from 'aribb24.js';
import { afterEach, describe, expect, test } from 'vitest';

import { captionFeeder } from './captionFeeder';

const { muxDatagroup, muxIndependentPES } = library;

type Type = 'Caption' | 'Superimpose';

const feeders: library.MPEGTSFeeder[] = [];

afterEach(() => {
  for (const feeder of feeders.splice(0)) {
    feeder.destroy();
  }
});

const create = (type: Type = 'Caption') => {
  const feeder = captionFeeder(library, type);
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

// id3 は、HLS のセグメントに入れて届く、字幕の PES を持つ ID3 (PRIV フレーム 1 つ) を作る。
const id3 = (pes: ArrayBuffer) => {
  const owner = new TextEncoder().encode('aribb24.js\0');
  // ID3v2.4 の大きさは、1 バイトに 7 ビットずつ入れる。
  const size = (n: number) => [(n >> 21) & 0x7f, (n >> 14) & 0x7f, (n >> 7) & 0x7f, n & 0x7f];
  const body = [...owner, ...new Uint8Array(pes)];
  const frame = [...new TextEncoder().encode('PRIV'), ...size(body.length), 0, 0, ...body];

  return new Uint8Array([
    ...new TextEncoder().encode('ID3'),
    4,
    0,
    0,
    ...size(frame.length),
    ...frame,
  ]);
};

// textAt は、時刻 time に出ている字幕の文を返す。aribb24.js は、初めの content で字幕を読み始め、タイマーを使わずに Promise だけで読む。
// Promise の処理は次のタイマーまでにすべて済むので、0 ミリ秒のタイマーを挟めば、負荷に関わらず読み終えている。
const textAt = async (feeder: library.MPEGTSFeeder, time: number) => {
  feeder.content(time);
  await new Promise((resolve) => setTimeout(resolve, 0));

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

  test('HLS の ID3 で届く字幕も、同じように待つ', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedID3(id3(statement('one')), 1);
    expect(await textAt(feeder, 2)).toBe('');

    feeder.feedID3(id3(management()), 3);
    expect(await textAt(feeder, 2)).toBe('one');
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

  test('字幕管理より先に再生が進んでいても、届いたら今の字幕を出す', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(statement('one'), 1);
    feeder.feedB24(statement('two'), 2);
    expect(await textAt(feeder, 3)).toBe('');

    feeder.feedB24(management(), 4);
    expect(await textAt(feeder, 3.5)).toBe('two');
  });

  test('待っている字幕文に、違うグループの字幕管理を添えない', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(statement('one'), 1);
    feeder.feedB24(management('Caption', 1), 3);
    feeder.feedB24(statement('two', 'Caption', 1), 5);

    // 添えると、グループの切り替わりで消えるはずの字幕が、次の字幕まで残る。
    expect(await textAt(feeder, 4)).toBe('');
    expect(await textAt(feeder, 6)).toBe('two');
  });

  test('前のグループまでシークで戻っても、そのグループの字幕を出し、切り替わりで消す', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(management(), 1);
    feeder.feedB24(statement('one'), 3);
    feeder.feedB24(management('Caption', 1), 5);
    feeder.feedB24(statement('two', 'Caption', 1), 7);
    expect(await textAt(feeder, 8)).toBe('two');

    feeder.onSeeking();
    await textAt(feeder, 2);
    expect(await textAt(feeder, 4)).toBe('one');
    expect(await textAt(feeder, 6)).toBe('');
  });

  test('途中で切れた字幕管理は使わず、前に届いたものを使う', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    const broken = management().slice(0, 12);
    feeder.feedB24(broken, 1);
    feeder.feedB24(statement('one'), 2);
    feeder.feedB24(management(), 3);
    feeder.feedB24(broken, 4);
    feeder.feedB24(statement('two'), 6);
    expect(await textAt(feeder, 2.5)).toBe('one');

    feeder.onSeeking();
    await textAt(feeder, 5);
    expect(await textAt(feeder, 7)).toBe('two');
  });

  test('読み直したら、前の字幕と字幕管理を使わない', async () => {
    const feeder = create();
    await textAt(feeder, 0);
    feeder.feedB24(management(), 1);
    feeder.feedB24(statement('old'), 2);
    feeder.clear();
    await textAt(feeder, 0);
    feeder.feedB24(statement('one'), 3);
    expect(await textAt(feeder, 4)).toBe('');

    feeder.feedB24(management(), 5);
    expect(await textAt(feeder, 4)).toBe('one');
  });
});
