// aribb24.js が、字幕管理を受け取るまでに始まった字幕を破棄しないようにする。

import type { ARIBB24CaptionData, MPEGTSFeeder } from 'aribb24.js';

// maxWaiting は、字幕管理を待つ間に保持する字幕文の数の上限。字幕文は 1 秒に数個しか届かないので、次の字幕管理が届くまでには足りる。
const maxWaiting = 256;

type Item = { data: Uint8Array; pts: number; dts: number };
type Group = ARIBB24CaptionData['group'];

// captionFeeder は、aribb24.js の MPEGTSFeeder を広げ、字幕管理の届く間隔が長い放送局でも、再生やシークの直後から字幕を描くものを作る。
//
// 放送は、字幕の言語などを示す字幕管理を、数秒おきに繰り返し送る。aribb24.js は、字幕管理を処理するまで、字幕文を読まずに破棄する。
// シークのたびに、処理した字幕管理も忘れるので、次の字幕管理の時刻までに始まった字幕が出ない。
// そこで、字幕管理が届くまでは字幕文を渡さずに待ち、届いた後は、字幕文ごとに、直前に届いた字幕管理を同じ時刻で先に渡す。
// 同じグループの字幕管理を続けて渡しても、aribb24.js は何もしない。
//
// 放送は、字幕管理と字幕文のグループ (A と B) を一緒に切り替え、aribb24.js は、字幕管理のグループが変わると画面を消す。
// 違うグループの字幕管理を添えると、消す時刻がずれるので、字幕管理はグループごとに保持する。
export function captionFeeder(
  {
    MPEGTSFeeder: Base,
    demuxIndependentPES,
    demuxDatagroup,
  }: Pick<typeof import('aribb24.js'), 'MPEGTSFeeder' | 'demuxIndependentPES' | 'demuxDatagroup'>,
  type: 'Caption' | 'Superimpose',
): MPEGTSFeeder {
  // read は、字幕の PES を読む。この層のものでないか、途中で切れていて aribb24.js が読めなければ null を返す。
  // 字幕と文字スーパーは別々に字幕管理を送るが、同じ PES がどちらの層にも渡る。
  const read = (data: Uint8Array): ARIBB24CaptionData | null => {
    try {
      const pes = demuxIndependentPES(data);

      return pes?.tag === type ? demuxDatagroup(pes.data) : null;
    } catch {
      return null;
    }
  };

  class CaptionFeeder extends Base {
    readonly #managements = new Map<Group, Uint8Array>();
    #waiting: (Item & { group: Group })[] = [];

    // feed は、feedB24 と feedID3 が、字幕の PES を取り出すたびに呼ぶ。
    protected override feed(data: Uint8Array, pts: number, dts: number): void {
      const caption = read(data);
      if (caption === null) {
        return;
      }
      const { group } = caption;
      if (caption.tag === 'CaptionManagement') {
        this.#managements.set(group, data);
        const waiting = this.#waiting;
        this.#waiting = [];
        for (const item of waiting) {
          this.#feedStatement(item, item.group);
        }
        super.feed(data, pts, dts);

        return;
      }
      if (this.#managements.size === 0) {
        this.#waiting.push({ data, pts, dts, group });
        if (this.#waiting.length > maxWaiting) {
          this.#waiting.shift();
        }

        return;
      }
      this.#feedStatement({ data, pts, dts }, group);
    }

    // #feedStatement は、字幕文を、同じグループの字幕管理を先に渡してから渡す。同じグループのものがまだ届いていなければ、字幕文だけを渡す。
    #feedStatement({ data, pts, dts }: Item, group: Group): void {
      const management = this.#managements.get(group);
      if (management !== undefined) {
        super.feed(management, pts, dts);
      }
      super.feed(data, pts, dts);
    }

    // clear は、読み直すときに呼ばれる。別の放送を読むことがあるので、前の字幕管理は使わない。
    override clear(): void {
      this.#managements.clear();
      this.#waiting = [];
      super.clear();
    }
  }

  return new CaptionFeeder({ receive: { type } });
}
