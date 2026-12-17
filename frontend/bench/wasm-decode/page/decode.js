// WASM でそのままデコードする方式の測定 (measureDecode)。読み込みは測定から外す (先に全部メモリに置く)。描画はしない。
// upload を付けると、製品の経路 (pictureRenderer.ts の upload) と同じく、デコードしたフレームの Y、U、V の 3 面を
// OffscreenCanvas の WebGL2 の R8 のテクスチャへ上げ、デコードとアップロードの時間を分けて返す (#2162)。
import { demux } from './ts.js';
import { createUploader } from './upload.js';
import { openFFmpegVideo, openProductVideo } from './video.js';

const quantile = (values, q) => {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))];
};

// timerResolution は、worker の performance.now() の粒度 (続けて読んで変わった差の最小) を返す。
// 粒度が粗いと、1 ms 未満の区間の分位は 0 か粒度の値になるので、平均と一緒に読む。
const timerResolution = () => {
  let min = Infinity;
  let last = performance.now();
  const end = last + 50;
  while (last < end) {
    const now = performance.now();
    if (now > last) {
      min = Math.min(min, now - last);
      last = now;
    }
  }
  return min;
};

// measureDecode は、映像 file を組み方 variant の WASM でデコードして計測し、結果を返す。worker からもメインスレッドからも呼べる。
export const measureDecode = async ({
  file,
  variant,
  checksum = false,
  upload = 'none',
  maxFrames = Infinity,
}) => {
  // uploader は、失敗しても finally で片付ける。メインスレッドで計測したときは、worker を止めて片付けられないため。
  let uploader = null;
  try {
    const { default: init } = await import(`./wasm/${variant}/dec.mjs`);
    const t0 = performance.now();
    const M = await init({ locateFile: (path) => `./wasm/${variant}/${path}` });
    // 音声は、どの組み方でも FFmpeg の AAC でデコードする。
    const vd = variant === 'product' ? await openProductVideo() : openFFmpegVideo(M);
    const initMs = performance.now() - t0;
    const response = await fetch(`./media/${file}`);
    if (!response.ok) throw new Error(`failed to fetch ${file}: ${response.status}`);
    const buf = await response.arrayBuffer();
    const td = performance.now();
    const { video, audio, ccErrors } = demux(buf);
    const demuxMs = performance.now() - td;

    const ad = M._dec_open(1);
    let cap = 1 << 20;
    let inp = M._malloc(cap);
    const ensure = (n) => {
      if (n > cap) {
        M._free(inp);
        cap = n * 2;
        inp = M._malloc(cap);
      }
    };
    uploader = upload === 'none' ? null : createUploader(upload);
    const times = [];
    // uploadTimes は PES ごとのアップロードの時間で、times に含まれる。times から差し引けば、デコードの時間になる。
    // flushTimes は PES ごとの gl.flush の時間で、times の外で計測する。
    const uploadTimes = [];
    const flushTimes = [];
    let uploadMs = 0;
    const sums = [];
    let frames = 0;
    let interlaced = 0;
    let firstFrameMs = -1;
    const vStart = performance.now();
    const drain = () => {
      for (let frame = vd.next(); frame; frame = vd.next()) {
        frames++;
        if (firstFrameMs < 0) firstFrameMs = performance.now() - vStart;
        if (frame.interlaced) interlaced++;
        if (uploader) {
          const t = performance.now();
          uploader.upload(frame);
          uploadMs += performance.now() - t;
        }
        if (checksum && frames <= 60) {
          // 先頭の Y の和で、ネイティブの ffmpeg と同じ絵が出ているかを見る
          const { width: w, height: h, heap, planes } = frame;
          const { pointer: p, stride: ls } = planes[0];
          let s = 0;
          for (let y = 0; y < h; y++) {
            const row = heap.subarray(p + y * ls, p + y * ls + w);
            for (let x = 0; x < w; x++) s += row[x];
          }
          sums.push(s);
        }
      }
    };
    // truncated は、maxFrames に達して映像を打ち切ったか。
    let truncated = false;
    for (const pes of video) {
      if (frames >= maxFrames) {
        truncated = true;
        break;
      }
      const t = performance.now();
      uploadMs = 0;
      vd.push(pes.data, pes.pts);
      drain();
      times.push(performance.now() - t);
      if (uploader) {
        uploadTimes.push(uploadMs);
        // 製品では画面の切り替わりごとに描いて送り出す。ここでは描かないので、フレームごとに送り出し、GL の命令をバッファし続けないようにする。
        const tf = performance.now();
        uploader.flush();
        flushTimes.push(performance.now() - tf);
      }
    }
    vd.finish();
    drain();
    const videoMs = performance.now() - vStart;
    const sum = (xs) => xs.reduce((a, b) => a + b, 0);
    const split = uploader
      ? {
          upload,
          uploadAvgMs: sum(uploadTimes) / uploadTimes.length,
          uploadP50: quantile(uploadTimes, 0.5),
          uploadP95: quantile(uploadTimes, 0.95),
          flushAvgMs: sum(flushTimes) / flushTimes.length,
          flushP50: quantile(flushTimes, 0.5),
          flushP95: quantile(flushTimes, 0.95),
          decodeOnlyAvgMs: (sum(times) - sum(uploadTimes)) / times.length,
          decodeOnlyP50: quantile(
            times.map((t, i) => t - uploadTimes[i]),
            0.5,
          ),
          decodeOnlyP95: quantile(
            times.map((t, i) => t - uploadTimes[i]),
            0.95,
          ),
          gl: uploader.info,
          // glError は、計測の終わりの gl.getError()。0 でなければ、アップロードが失敗して速く見えているおそれがある。
          glError: uploader.error(),
        }
      : { upload };

    // 映像を打ち切ったときは、音のデコードを省く。全体の音を数えると、打ち切った映像と釣り合わず、fps がずれる。
    const aStart = performance.now();
    let samples = 0;
    let audioErrors = 0;
    // ADTS の区切りは JS で付け、ヘッダの解釈はデコーダに任せる
    for (const pes of truncated ? [] : audio) {
      const d = pes.data;
      for (let o = 0; o + 7 <= d.length;) {
        if (d[o] !== 0xff || (d[o + 1] & 0xf0) !== 0xf0) {
          o++;
          continue;
        }
        const len = ((d[o + 3] & 3) << 11) | (d[o + 4] << 3) | (d[o + 5] >> 5);
        if (len < 7 || o + len > d.length) break;
        ensure(len);
        M.HEAPU8.set(d.subarray(o, o + len), inp);
        if (M._dec_send(ad, inp, len, -1) < 0) audioErrors++;
        while (M._dec_receive(ad) === 0) samples += M._frame_nb_samples(ad);
        o += len;
      }
    }
    M._dec_send(ad, 0, 0, -1);
    while (M._dec_receive(ad) === 0) samples += M._frame_nb_samples(ad);
    const audioMs = performance.now() - aStart;
    const totalMs = demuxMs + videoMs + audioMs;
    return {
      ok: true,
      kind: 'decode',
      file,
      variant,
      initMs,
      demuxMs,
      ccErrors,
      videoPes: video.length,
      frames,
      interlaced,
      firstFrameMs,
      videoMs,
      audioMs,
      // TS → PES と音のデコードまで含めた速さ。変換の方式も TS の読み解きと音を含むので、比較するのはこちら。
      // 映像を打ち切ったときは、TS → PES を全体で数えていて釣り合わないので出さない (null)。
      fps: truncated ? null : frames / (totalMs / 1000),
      videoFps: frames / (videoMs / 1000),
      avgMs: times.reduce((a, b) => a + b, 0) / times.length,
      measuredPes: times.length,
      p50: quantile(times, 0.5),
      p95: quantile(times, 0.95),
      p99: quantile(times, 0.99),
      max: Math.max(...times),
      samples,
      audioErrors,
      ...split,
      timer: timerResolution(),
      crossOriginIsolated: self.crossOriginIsolated ?? null,
      sums,
      thread: self.document ? 'main' : 'worker',
    };
  } catch (error) {
    return {
      ok: false,
      kind: 'decode',
      file,
      variant,
      upload,
      error: String(error?.stack ?? error),
    };
  } finally {
    uploader?.destroy();
  }
};
