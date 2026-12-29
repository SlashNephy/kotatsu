// VsyncGate は、メインスレッドから届いた画面の切り替わりの通知のうち、溜まっていたものを最後の 1 つにまとめる。
// 描画が画面の切り替わりより遅いと、worker が描画の終わりを待つ間に次の通知が溜まる。溜まった分をすべて描くと、
// 見えないフレームの描画の命令が GPU プロセスに積み上がり、次に待つ時間がさらに延びて、通知がもっと溜まる。
// GPU プロセスはほかのタブと共用なので、このタブを閉じても、積み上がった分を描き終えるまで、ほかの画面まで止まる。
//
// worker は届いているメッセージの数を読めないので、最初の通知で自分にメッセージを送り、それが届いたときに処理する。
// メッセージは届いた順に処理されるので、その時点で、溜まっていた通知はすべて push に渡っている。
export class VsyncGate {
  private latest: number | null = null;
  private waiting = false;
  private readonly channel = new MessageChannel();

  constructor(handle: (time: number) => void) {
    this.channel.port1.onmessage = () => {
      this.waiting = false;
      const time = this.latest;
      this.latest = null;
      if (time !== null) {
        handle(time);
      }
    };
  }

  // push は、画面が切り替わった時刻 time を受け取る。
  push(time: number): void {
    this.latest = time;
    if (!this.waiting) {
      this.waiting = true;
      this.channel.port2.postMessage(null);
    }
  }

  // clear は、まだ処理していない通知を破棄する。
  clear(): void {
    this.latest = null;
  }

  // close は、メッセージのやり取りを終える。
  close(): void {
    this.channel.port1.close();
  }
}
