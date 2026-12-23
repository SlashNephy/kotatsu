// worker (スレッド) を並べて仕事をこなす。WASM の状態を持ち越さず、異常終了しても巻き込まないよう、仕事ごとに新しい worker を立てる。
import { availableParallelism } from 'node:os';
import { Worker } from 'node:worker_threads';

// runJobs は、jobs を url の worker で並べて処理し、結果を jobs の順に返す。timeoutMs を過ぎた worker は止め、error を結果にする。
export async function runJobs(url, jobs, { concurrency, timeoutMs = 120_000 } = {}) {
  const results = Array.from({ length: jobs.length });
  const queue = jobs.keys();
  const width = concurrency ?? Math.max(1, Math.min(12, availableParallelism() - 2));
  await Promise.all(
    Array.from({ length: width }, async () => {
      for (const index of queue) {
        results[index] = await runJob(url, jobs[index], timeoutMs);
      }
    }),
  );
  return results;
}

function runJob(url, job, timeoutMs) {
  return new Promise((resolve) => {
    // FFmpeg の WASM は、壊れたデータを読むたびに stderr へ書く。検査の結果には要らないので出さない。
    const worker = new Worker(url, { workerData: job, stderr: true, stdout: true });
    worker.stderr.resume();
    worker.stdout.resume();
    const timer = setTimeout(() => {
      resolve({ error: `timed out after ${timeoutMs} ms` });
      void worker.terminate();
    }, timeoutMs);
    const finish = (result) => {
      clearTimeout(timer);
      resolve(result);
      void worker.terminate();
    };
    worker.once('message', finish);
    worker.once('error', (error) => finish({ error: String(error?.message ?? error) }));
    worker.once('exit', (code) => finish({ error: `worker exited with ${code}` }));
  });
}
