/// <reference lib="webworker" />
// ブラウザ内でデコードする経路 (設計書 7.2) で、独自実装のデコーダを手伝う worker。decodeHelpers.ts が立てる。
// デコーダと同じモジュールとメモリを受け取り、止められるまで、映像の行のデコードを分担する。
import init, { helpDecoding } from '@kotatsu/mpeg2-decoder/threads';

import type { DecodeHelp } from './decodeHelpers';

self.onmessage = (event: MessageEvent<DecodeHelp>) => {
  // 専用の Worker に送れるのは、作った画面のスレッドだけで、そのメッセージの origin は空になる。decodeWorker.ts と同じく、ほかの origin のものは読まない。
  if (event.origin !== '' && event.origin !== self.location.origin) {
    return;
  }
  const { module, memory } = event.data;
  init({ module_or_path: module, memory })
    .then(() => {
      // helpDecoding は戻らないので、手伝えるようになったことを先に通知する。
      self.postMessage('ready');
      helpDecoding();
    })
    // Promise の失敗は Worker の error イベントにならないので、立てた側に届くよう、例外として報告する。
    .catch((error: unknown) => self.reportError(error));
};
