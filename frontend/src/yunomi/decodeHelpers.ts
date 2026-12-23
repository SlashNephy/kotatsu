// ブラウザ内でデコードする経路 (設計書 7.2) で、独自実装のデコーダを手伝う worker (decodeHelperWorker.ts) を、メインスレッドから立てる。

// DecodeHelp は、手伝う worker の数と、渡すもの。デコーダと同じモジュールと、共有メモリを渡す。
export type DecodeHelp = {
  count: number;
  module: WebAssembly.Module;
  memory: WebAssembly.Memory;
};

// startDecodeHelpers は、手伝う worker を立て、止める関数を返す。onReady は、手伝えるようになるたびに呼ぶ。
// デコードする worker の中では立てない。Chromium は、眠っている子の worker が終わるのを 2 秒待ってから親を止めるので、
// 再生を止めても、その間は配信の接続が切れず、チューナーをつかんだままになるため。
export function startDecodeHelpers(help: DecodeHelp, onReady: () => void): () => void {
  const helpers = Array.from({ length: help.count }, () => {
    const helper = new Worker(new URL('./decodeHelperWorker.ts', import.meta.url), {
      type: 'module',
    });
    helper.onmessage = onReady;
    // 手伝う worker が欠けても、デコーダは残りのスレッドでデコードする。
    helper.onerror = (event) => {
      console.warn('a decoding helper failed', event.message);
      helper.terminate();
    };
    helper.postMessage(help);

    return helper;
  });

  return () => {
    for (const helper of helpers) {
      helper.terminate();
    }
  };
}
