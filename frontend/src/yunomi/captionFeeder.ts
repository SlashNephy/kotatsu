// aribb24.js が、字幕管理を受け取るまでに始まった字幕を捨てないようにする。

import type { MPEGTSFeeder } from 'aribb24.js';

// dataIdentifiers は、字幕の PES の先頭の、字幕か文字スーパーかを示す値 (ARIB STD-B24)。
const dataIdentifiers = { Caption: 0x80, Superimpose: 0x81 } as const;

// maxWaiting は、字幕管理を待つ間に保持する字幕文の数の上限。字幕文は 1 秒に数個しか届かないので、次の字幕管理が届くまでには足りる。
const maxWaiting = 256;

type Item = { data: Uint8Array; pts: number; dts: number };

// captionFeeder は、aribb24.js の MPEGTSFeeder を広げ、字幕管理の届く間隔が長い放送局でも、再生やシークの直後から字幕を描くものを作る。
//
// 放送は、字幕の言語などを示す字幕管理を、数秒おきに繰り返し送る。aribb24.js は、字幕管理を処理するまで、字幕文を読まずに破棄する。
// シークのたびに、処理した字幕管理も忘れるので、次の字幕管理の時刻までに始まった字幕が出ない。
// そこで、字幕管理が届くまでは字幕文を渡さずに待ち、届いた後は、字幕文ごとに、直前に届いた字幕管理を同じ時刻で先に渡す。
// 同じグループの字幕管理を続けて渡しても、aribb24.js は何もしない。
export function captionFeeder(
  Base: typeof MPEGTSFeeder,
  type: keyof typeof dataIdentifiers,
): MPEGTSFeeder {
  class CaptionFeeder extends Base {
    management: Uint8Array | null = null;
    waiting: Item[] = [];

    // feed は、feedB24 と feedID3 が、字幕の PES を取り出すたびに呼ばれる。
    protected override feed(data: Uint8Array, pts: number, dts: number): void {
      // 字幕と文字スーパーは、別々に字幕管理を送る。同じ PES がどちらの層にも渡るので、この層のものだけを扱う。
      if (data[0] !== dataIdentifiers[type]) {
        return;
      }
      if (isManagement(data)) {
        this.management = data;
        for (const item of this.waiting) {
          super.feed(data, item.pts, item.dts);
          super.feed(item.data, item.pts, item.dts);
        }
        this.waiting = [];
        super.feed(data, pts, dts);

        return;
      }
      if (this.management === null) {
        this.waiting.push({ data, pts, dts });
        if (this.waiting.length > maxWaiting) {
          this.waiting.shift();
        }

        return;
      }
      super.feed(this.management, pts, dts);
      super.feed(data, pts, dts);
    }

    // clear は、読み直すときに呼ばれる。別の放送を読むことがあるので、前の字幕管理は使わない。
    override clear(): void {
      this.management = null;
      this.waiting = [];
      super.clear();
    }
  }

  return new CaptionFeeder({ receive: { type } });
}

// isManagement は、字幕の PES が字幕管理かどうかを返す。データグループの ID は、PES のヘッダーの後の 1 バイトの上位 6 ビットで、
// 字幕管理では下位 4 ビットが 0、字幕文では言語の番号になる。
function isManagement(data: Uint8Array): boolean {
  const group = data[3 + ((data[2] ?? 0) & 0x0f)];

  return group !== undefined && ((group >> 2) & 0x0f) === 0;
}
