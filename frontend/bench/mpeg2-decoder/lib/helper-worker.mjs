// デコードを手伝うスレッド。デコーダと同じモジュールとメモリを受け取り、止められるまで、行のデコードを分担する。
import { parentPort, workerData } from 'node:worker_threads';

const { glue, module, memory } = workerData;
const { default: init, helpDecoding } = await import(glue);
await init({ module_or_path: module, memory });
// helpDecoding は戻らないので、準備ができたことを先に通知する。
parentPort.postMessage('ready');
helpDecoding();
