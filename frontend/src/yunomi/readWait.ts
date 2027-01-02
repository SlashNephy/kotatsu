// この端末でデコードする経路の worker が、配信を読むのを自分で待ったかを数える (#3068、設計書 7.5)。
// 待っている間に届く量は回線の速さを表さないので、画面へ送る様子に添え、回線の判定に使わせない。

// ReadWait は、前に確認してから、読むのを待ったか。
export class ReadWait {
  #waiting = false;
  #waited = false;

  // start は、読むのを待ち始めたことを通知する。
  start(): void {
    this.#waiting = true;
    this.#waited = true;
  }

  // stop は、待ち終えて、続きを読み始めることを通知する。
  stop(): void {
    this.#waiting = false;
  }

  // take は、前に呼んでから今までに、読むのを待ったかを返す。待ち続けている間は、いつも true。
  take(): boolean {
    const waited = this.#waited;
    this.#waited = this.#waiting;

    return waited;
  }
}
