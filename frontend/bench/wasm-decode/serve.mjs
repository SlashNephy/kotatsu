// 測定のページを配信する静的なサーバ。実機からも開けるよう、待ち受ける場所は引数で変えられる。
//
//   /          page/ (測定のページ)
//   /wasm/product/  製品の WASM。video.js と video.wasm は独自のデコーダ (vendor/mpeg2-decoder)、
//                   dec.mjs と decoder.wasm は FFmpeg (vendor/ffmpeg)。/wasm/product-ffmpeg/ は、FFmpeg だけを返す
//   /wasm/     .work/out/ (build.sh で組んだ WASM)
//   /media/    .work/media/ (make-media.sh で作った TS)。Range に応える
//   /m2h/      mpeg2toh264 の worker (/m2h/worker.js) と WASM (public/mpeg2toh264)
//   PUT /save/<名前>  mpeg2toh264 の出力を .work/save/ に書く (PSNR とフレーム数を計測するため)
//   POST /results     測定のページが送る結果の 1 行を .work/results.jsonl に足す
//
// 使い方: node serve.mjs [ポート] [待ち受けるアドレス]
// 環境変数 SERVE_TLS_CERT と SERVE_TLS_KEY に証明書と秘密鍵のファイルを渡すと、https で配信する。
// Safari 27 は、安全な文脈でない (http の) ページでは、JavaScript と WASM を JIT なしで動かすため (#2162)。
import { createReadStream, createWriteStream, readFileSync } from 'node:fs';
import { appendFile, mkdir, readdir, stat } from 'node:fs/promises';
import { createServer as createHttpServer } from 'node:http';
import { createServer as createHttpsServer } from 'node:https';
import { extname, join, normalize, resolve, sep } from 'node:path';
import { pipeline } from 'node:stream/promises';

const here = import.meta.dirname;
const frontend = resolve(here, '..', '..');
const port = Number(process.argv[2] ?? 18516);
const host = process.argv[3] ?? '127.0.0.1';

const mounts = [
  ['/wasm/', join(here, '.work', 'out')],
  ['/media/', join(here, '.work', 'media')],
  ['/m2h/', join(frontend, 'public', 'mpeg2toh264')],
  ['/', join(here, 'page')],
];
const types = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.mjs': 'text/javascript',
  '.wasm': 'application/wasm',
  '.ts': 'video/mp2t',
  '.json': 'application/json',
};

// mpeg2toh264 の worker のファイル名は、ビルドのたびに変わる。/m2h/worker.js で、そのときの worker を返す。
const m2hWorker = async () => {
  const dir = join(frontend, 'vendor', 'mpeg2toh264', 'player', 'dist', 'assets');
  const name = (await readdir(dir)).find((entry) => /^worker-.*\.js$/.test(entry));
  return name ? join(dir, name) : null;
};

// 製品の WASM は、組み方の名前 product (独自のデコーダ) と product-ffmpeg (FFmpeg) で返す。
// FFmpeg は、build.sh で組んだものと同じ形 (dec.mjs と、それが読む WASM) にする。
const product = {
  '/wasm/product/video.js': join(frontend, 'vendor', 'mpeg2-decoder', 'dist', 'decoder.js'),
  '/wasm/product/video.wasm': join(frontend, 'public', 'mpeg2-decoder', 'decoder.wasm'),
  '/wasm/product/dec.mjs': join(frontend, 'vendor', 'ffmpeg', 'decoder', 'dist', 'decoder.js'),
  '/wasm/product/decoder.wasm': join(frontend, 'public', 'ffmpeg', 'decoder.wasm'),
  '/wasm/product-ffmpeg/dec.mjs': join(
    frontend,
    'vendor',
    'ffmpeg',
    'decoder',
    'dist',
    'decoder.js',
  ),
  '/wasm/product-ffmpeg/decoder.wasm': join(frontend, 'public', 'ffmpeg', 'decoder.wasm'),
};

const locate = async (pathname) => {
  if (pathname === '/m2h/worker.js') return m2hWorker();
  if (Object.hasOwn(product, pathname)) return product[pathname];
  for (const [prefix, dir] of mounts) {
    if (pathname.startsWith(prefix)) {
      const path = normalize(join(dir, pathname.slice(prefix.length) || 'index.html'));
      return path === dir || path.startsWith(dir + sep) ? path : null;
    }
  }
  return null;
};

// 片方だけを渡したら、http で黙って配信せずに止める。Safari を http で計測してしまわないように。
if (Boolean(process.env.SERVE_TLS_CERT) !== Boolean(process.env.SERVE_TLS_KEY)) {
  throw new Error('set both SERVE_TLS_CERT and SERVE_TLS_KEY to serve over https');
}
const tls =
  process.env.SERVE_TLS_CERT && process.env.SERVE_TLS_KEY
    ? {
        cert: readFileSync(process.env.SERVE_TLS_CERT),
        key: readFileSync(process.env.SERVE_TLS_KEY),
      }
    : null;
const handler = async (req, res) => {
  res.setHeader('Cache-Control', 'no-store');
  try {
    const { pathname } = new URL(req.url ?? '/', 'http://localhost');
    const save = /^\/save\/([\w.-]+)$/.exec(pathname);
    if (req.method === 'PUT' && save?.[1]) {
      const dir = join(here, '.work', 'save');
      await mkdir(dir, { recursive: true });
      await pipeline(req, createWriteStream(join(dir, save[1])));
      res.writeHead(201).end();
      return;
    }
    // POST /results は、測定のページが送る結果の 1 行を .work/results.jsonl に足す。実機の画面から結果をコピーしなくても受け取れるようにするため。
    if (req.method === 'POST' && pathname === '/results') {
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const line = Buffer.concat(chunks).toString('utf8').replaceAll('\n', ' ');
      await mkdir(join(here, '.work'), { recursive: true });
      await appendFile(join(here, '.work', 'results.jsonl'), `${line}\n`);
      res.writeHead(204).end();
      return;
    }
    const path = await locate(decodeURIComponent(pathname));
    const info = path ? await stat(path).catch(() => null) : null;
    if (!path || !info?.isFile()) {
      res.writeHead(404).end();
      return;
    }
    const headers = {
      'Content-Type': types[extname(path)] ?? 'application/octet-stream',
      'Accept-Ranges': 'bytes',
    };
    const range = /^bytes=(\d*)-(\d*)$/.exec(req.headers.range ?? '');
    if (range) {
      const [, first, last] = range;
      const start = first === '' ? info.size - Number(last) : Number(first);
      const end =
        first !== '' && last !== '' ? Math.min(Number(last), info.size - 1) : info.size - 1;
      if ((first === '' && last === '') || start < 0 || start > end) {
        res.writeHead(416, { 'Content-Range': `bytes */${info.size}` }).end();
        return;
      }
      res.writeHead(206, {
        ...headers,
        'Content-Range': `bytes ${start}-${end}/${info.size}`,
        'Content-Length': end - start + 1,
      });
      await pipeline(createReadStream(path, { start, end }), res);
      return;
    }
    res.writeHead(200, { ...headers, 'Content-Length': info.size });
    await pipeline(createReadStream(path), res);
  } catch (error) {
    console.error(error);
    if (!res.headersSent) res.writeHead(500);
    res.end();
  }
};
const server = tls ? createHttpsServer(tls, handler) : createHttpServer(handler);
server.listen(port, host, () =>
  console.log(`serving on ${tls ? 'https' : 'http'}://${host}:${port}/`),
);
