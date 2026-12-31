import { execFileSync } from 'node:child_process';
import { existsSync, readdirSync, readFileSync, realpathSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import babel from '@rolldown/plugin-babel';
import { tanstackRouter } from '@tanstack/router-plugin/vite';
import react, { reactCompilerPreset } from '@vitejs/plugin-react';
import { VitePWA } from 'vite-plugin-pwa';
import { defineConfig, lazyPlugins, type Connect, type Plugin, type ProxyOptions } from 'vite-plus';

import { demoStream } from './demo/plugin';

// ビルドした SPA は、Go のバイナリに埋め込む (設計書 2.3)。backend/internal/web/webui/embed.go が、その dist/app を埋め込む。
// dist 自体は、未ビルドでも go build が通るように、空の .gitkeep だけを置いてリポジトリに残す。
// devAPI は、開発サーバーが API をプロキシする先。
// 開発用の Compose では、KOTATSU_DEV_API で Kotatsu のコンテナを指す。
// Compose の外で mise run //frontend:dev を動かすときは、手元で起動した Kotatsu (既定は 127.0.0.1:8080) にプロキシする。
// 空の値は、渡していないものとして扱う。
const devAPI =
  process.env.KOTATSU_DEV_API || `http://127.0.0.1:${process.env.KOTATSU_DEV_PORT || '8080'}`;

// devHttps は、開発サーバーを https で配信するための証明書と秘密鍵 (#2121)。https のページでしか使えない機能
// (Chrome がタブを切り替えたときに自動で開くピクチャーインピクチャーなど) を、開発中にも確認できるようにする。
// mise run dev:cert が mkcert で作り、開発用の Compose と mise run //frontend:dev が KOTATSU_DEV_TLS_* で渡す。
// 渡していなければ (テストや Storybook が設定を読むとき)、https にしない。
function devHttps(): { cert: Buffer; key: Buffer } | undefined {
  const cert = process.env.KOTATSU_DEV_TLS_CERT;
  const key = process.env.KOTATSU_DEV_TLS_KEY;
  if (!cert || !key) {
    return undefined;
  }

  return { cert: readFileSync(cert), key: readFileSync(key) };
}
const devServerHttps = devHttps();
// devForwarded は、プロキシに X-Forwarded-* を付けるか。https で配信するときだけ付け、tenban に https のオリジンを使わせる。
const devForwarded = devServerHttps !== undefined;

// closeUpstreamOnAbort は、ブラウザが応答の途中で接続を切ったら、tenban への接続も閉じる (#2525)。
// 開発サーバーは https では HTTP/2 で配信する。HTTP/2 の応答は、ブラウザがストリームを取り消すと、書き終えていなくても
// writableFinished を true にして close を出す。そのため Vite のプロキシは書き終えたものとみなし、tenban への接続を閉じない。
// ライブの映像や GraphQL の購読 (SSE) を閉じても、tenban がチューナーのストリームを読み続けるのはこのためである。
// 書き終えたかを writableEnded で見直し、書き終える前に閉じたときは、tenban への接続を閉じる。
const closeUpstreamOnAbort: NonNullable<ProxyOptions['configure']> = (proxy) => {
  proxy.on('proxyReq', (proxyReq, _req, res) => {
    res.on('close', () => {
      if (!res.writableEnded) {
        proxyReq.destroy();
      }
    });
  });
};

// inlineAppleTouchIcon は、index.html の apple-touch-icon を、public/icons の PNG の data: URL に置き換える (#582)。
// iOS 27 の「ホーム画面に追加」は、URL で指したアイコンを読み込めず、タイトルの頭文字のタイルを出す。
// data: URL なら、別のリクエストなしにアイコンを渡せる。
function inlineAppleTouchIcon(): Plugin {
  const placeholder = '__KOTATSU_APPLE_TOUCH_ICON__';

  return {
    name: 'kotatsu:inline-apple-touch-icon',
    transformIndexHtml(html) {
      const icon = readFileSync(
        new URL('./public/icons/apple-touch-icon-180.png', import.meta.url),
      );

      return html.replace(placeholder, `data:image/png;base64,${icon.toString('base64')}`);
    },
  };
}

// preloadLatinFont は、本文のフォントのうち、英数字のファイル (太さ 400 と 700。1 つ 22 KB ほど) を先に読み込む link を index.html に足す。
// 英数字の幅はフォントごとに違うので、端末のフォントで描いた後に替わると、折り返しが変わって下の内容が動く。
// 日本語の文字の幅はどのフォントでもほぼ同じなので、先に読み込まない。
function preloadLatinFont(): Plugin {
  return {
    name: 'kotatsu:preload-latin-font',
    apply: 'build',
    transformIndexHtml: {
      order: 'post',
      handler(_html, { bundle, path }) {
        // Storybook の画面 (iframe.html) は、本文のフォントを読まない。
        if (path !== '/index.html') {
          return [];
        }

        return ['400', '700'].map((weight) => {
          const name = `m-plus-rounded-1c-latin-${weight}-normal.woff2`;
          const file = Object.values(bundle ?? {}).find(
            (output) => output.type === 'asset' && output.names.includes(name),
          );
          if (file === undefined) {
            throw new Error(`the font to preload is not in the bundle: ${name}`);
          }

          return {
            tag: 'link',
            attrs: {
              rel: 'preload',
              as: 'font',
              type: 'font/woff2',
              href: `/${file.fileName}`,
              crossorigin: true,
            },
            injectTo: 'head' as const,
          };
        });
      },
    },
  };
}

// BundledPackage は、画面に同梱するパッケージ 1 つと、そのライセンスの文書。licenses.json に書き、/about の画面が読む (#1604)。
type BundledPackage = {
  name: string;
  version: string;
  license: string;
  homepage: string | null;
  files: { name: string; text: string }[];
  // generated は、パッケージにライセンスの文書がないので、package.json の license と author から作ったときに真になる。
  generated: boolean;
};

// licenseFile は、パッケージの直下にある、ライセンスの文書と NOTICE のファイルの名前。
const licenseFile = /^(licen[cs]e|copying|notice)([.\-_].*)?$/i;

// packagesWithoutLicenseFile は、ライセンスの文書を持たずに公開されているパッケージ。どれも package.json で MIT を宣言しているので、
// MIT の文に author を著作権者として入れて示す。ここにないパッケージで文書が見つからなければ、ビルドを止める。
const packagesWithoutLicenseFile = new Set([
  '@nodable/entities',
  '@zxcvbn-ts/core',
  'react-remove-scroll-bar',
  'tr46',
]);

const mitLicenseText = (holder: string) => `MIT License

Copyright (c) ${holder}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`;

// readPackage は、dir のパッケージの package.json とライセンスの文書を読む。
function readPackage(dir: string): BundledPackage {
  const manifest = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')) as {
    name: string;
    version: string;
    license?: string;
    homepage?: string;
    author?: string | { name?: string };
  };
  const files = readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isFile() && licenseFile.test(entry.name))
    .map((entry) => ({ name: entry.name, text: readFileSync(join(dir, entry.name), 'utf8') }))
    .sort((a, b) => a.name.localeCompare(b.name));
  const license = manifest.license ?? 'UNKNOWN';
  let generated = false;
  if (files.length === 0) {
    const author = typeof manifest.author === 'string' ? manifest.author : manifest.author?.name;
    if (
      !packagesWithoutLicenseFile.has(manifest.name) ||
      license !== 'MIT' ||
      author === undefined
    ) {
      throw new Error(`no license file found for ${manifest.name}@${manifest.version}`);
    }
    // author は「名前 <メールアドレス>」の形なので、メールアドレスの前の名前だけを著作権者にする。
    const holder = author.split('<', 1)[0]?.trim() ?? '';
    files.push({ name: 'LICENSE', text: mitLicenseText(holder) });
    generated = true;
  }

  return {
    name: manifest.name,
    version: manifest.version,
    license,
    homepage: manifest.homepage ?? null,
    files,
    generated,
  };
}

// bundledLicenses は、画面に同梱するパッケージと、そのライセンスの文書の一覧を licenses.json に出力する (設計書 付録 B、#1604)。
// 同梱するのは、dependencies とその依存 (pnpm licenses list --prod) と、dependencies に置いたワークスペースのパッケージ
// (vendor/ の mpeg2toh264) である。Service Worker に入れる workbox も dependencies にあるので、ここに含まれる。
// 一覧は、依存を上げるたびに変わるので、リポジトリには置かず、ビルドのたびに作る。/about の画面を開いたときだけ読む。
function bundledLicenses(): Plugin {
  const root = fileURLToPath(new URL('.', import.meta.url));

  return {
    name: 'kotatsu:bundled-licenses',
    apply: 'build',
    generateBundle() {
      const listed = JSON.parse(
        execFileSync('pnpm', ['licenses', 'list', '--prod', '--json'], {
          cwd: root,
          encoding: 'utf8',
        }),
      ) as Record<string, { paths: string[] }[]>;
      // paths には、バージョンごとのディレクトリと、依存の組み合わせごとに同じバージョンを別に置いたディレクトリが並ぶ。
      // 同じパッケージの同じバージョンは 1 つにし、バージョンが違えば、それぞれ同梱するので分けて並べる。
      const dirs = Object.values(listed).flatMap((packages) =>
        packages.flatMap((pkg) => pkg.paths),
      );
      const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')) as {
        dependencies: Record<string, string>;
      };
      for (const [name, spec] of Object.entries(manifest.dependencies)) {
        if (spec.startsWith('workspace:')) {
          dirs.push(realpathSync(join(root, 'node_modules', name)));
        }
      }
      const unique = new Map(
        dirs.map(readPackage).map((pkg) => [`${pkg.name}@${pkg.version}`, pkg] as const),
      );
      const packages = [...unique.values()].sort(
        (a, b) => a.name.localeCompare(b.name) || a.version.localeCompare(b.version),
      );
      this.emitFile({ type: 'asset', fileName: 'licenses.json', source: JSON.stringify(packages) });
    },
  };
}

// mpeg2toh264Sources は、mpeg2toh264 の、上流に加えた修正 (patches/) とライセンスの文書を、WebAssembly の隣
// (/mpeg2toh264/) に配信する (設計書 7.2、付録 B)。yadif は LGPL なので、ライセンスの文書とソースの入手先と一緒に置く。
// vendor/ と同じファイルを public/ にもコミットしないよう、vendor/ から読んで、ビルドの出力に置き、開発サーバーでも配信する (#2652)。
// WebAssembly と yadif-SOURCE は、scripts/build-mpeg2toh264.sh が public/ に作る。
function mpeg2toh264Sources(): Plugin {
  const vendor = fileURLToPath(new URL('./vendor/mpeg2toh264', import.meta.url));
  const broadcastRatesSource = fileURLToPath(
    new URL('./src/yunomi/broadcastRates.ts', import.meta.url),
  );
  // files は、配信するパスと、vendor/mpeg2toh264/ の中のファイル。
  // 修正がすべて上流に入ると、patches/ はなくなる (git は空のディレクトリを持たない) ので、なければ修正はないものとする。
  const patches = () => {
    const dir = join(vendor, 'patches');

    return existsSync(dir)
      ? readdirSync(dir, { withFileTypes: true })
          .filter((entry) => entry.isFile() && entry.name.endsWith('.patch'))
          .map((entry) => [`mpeg2toh264/${entry.name}`, join(dir, entry.name)] as const)
      : [];
  };
  const files = () =>
    new Map([
      ['mpeg2toh264/LICENSE', join(vendor, 'player', 'LICENSE')],
      ['mpeg2toh264/LICENSE-third-party', join(vendor, 'player', 'LICENSE-third-party')],
      ['mpeg2toh264/yadif-LICENSE', join(vendor, 'yadif', 'LICENSE')],
      ...patches(),
      // ビルドのときにプレイヤーへ取り込む、放送の TS を数える処理 (#2665)。上流に加えた修正の一部なので、パッチと一緒に置く。
      ['mpeg2toh264/broadcast-rates.ts', broadcastRatesSource],
    ]);

  return {
    name: 'kotatsu:mpeg2toh264-sources',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const base = server.config.base;
        const path = req.url?.split('?', 1)[0] ?? '';
        const file = path.startsWith(base) ? files().get(path.slice(base.length)) : undefined;
        if (file === undefined) {
          next();

          return;
        }
        res.setHeader('Content-Type', 'text/plain; charset=utf-8');
        res.end(readFileSync(file));
      });
    },
    generateBundle() {
      for (const [fileName, file] of files()) {
        this.emitFile({ type: 'asset', fileName, source: readFileSync(file) });
      }
    },
  };
}

// workerDirectory は、worker のスクリプトを置くディレクトリ。画面が COEP を返すようになる前は assets/ の直下に置いていた。
// そのころにブラウザが 1 年の間キャッシュしたスクリプトには COEP がなく、同じ URL のまま使うと、ブラウザが worker を起動しない (設計書 10.4)。
const workerDirectory = 'assets/workers';

// crossOriginIsolation は、画面を crossOriginIsolated にするヘッダー (設計書 10.4) を、開発サーバーと vp preview でも返す。
// tenban (internal/web/spa) と同じく、ポップアップで開かれることのある認可とログインの画面には、COOP を付けない。
function crossOriginIsolation(): Plugin {
  const setHeaders: Connect.NextHandleFunction = (req, res, next) => {
    res.setHeader('Cross-Origin-Embedder-Policy', 'require-corp');
    if (!/^\/(authorize|login)(\/|\?|$)/.test(req.url ?? '')) {
      res.setHeader('Cross-Origin-Opener-Policy', 'same-origin');
    }
    next();
  };

  return {
    name: 'kotatsu:cross-origin-isolation',
    configureServer: ({ middlewares }) => void middlewares.use(setHeaders),
    configurePreviewServer: ({ middlewares }) => void middlewares.use(setHeaders),
  };
}

export default defineConfig(({ mode }) => ({
  plugins: lazyPlugins(() => [
    crossOriginIsolation(),
    // Relay のコンパイラが routes/ に生成する __generated__ は、ルートではない。
    tanstackRouter({
      target: 'react',
      // テストでは、画面の部品を別のファイルに分けない。分けると、最初のテストの中で読み込むので、テストの時間の上限を超えることがある。
      autoCodeSplitting: process.env.VITEST === undefined,
      routeFileIgnorePattern: '__generated__',
    }),
    react(),
    inlineAppleTouchIcon(),
    preloadLatinFont(),
    bundledLicenses(),
    mpeg2toh264Sources(),
    ...(mode === 'demo' ? [demoStream()] : []),
    // graphql`...` を、Relay のコンパイラが生成したアーティファクトの import に置き換える。
    babel({ presets: [reactCompilerPreset()], plugins: [['relay', { eagerEsModules: true }]] }),
    // PWA の外枠 (設計書 10.1)。Web Push の受信とナビゲーションは、自前の Service Worker (src/sw.ts) に書く。
    // デモは Service Worker を登録しないので、作らない。
    VitePWA({
      disable: mode === 'demo',
      strategies: 'injectManifest',
      srcDir: 'src',
      filename: 'sw.ts',
      // 登録は main.tsx で virtual:pwa-register から行う。CSP の nonce のない inline script を差し込ませない。
      injectRegister: false,
      injectManifest: {
        // 外枠だけを対象にする。見出しのフォントは、unicode-range ごとに 100 以上のファイルに分かれて
        // 3 MB ほどになるので含めない。オフラインでは、見出しもシステムフォントで出る。
        // ブラウザの中での変換の WebAssembly (500 KB ほど) と、ブラウザの中でデコードする経路の WebAssembly (1.3 MB ほど、#1516) は、
        // 端末に保存した録画 (#480) をオフラインで再生するのに要るので含める。どちらの経路も端末に保存した録画の再生で選べる (#2401)。
        // ffmpeg/ のライセンス文書とソースの入手先は、拡張子が当たらないので含めない。
        globPatterns: ['**/*.{js,css,html,png,svg,webmanifest,wasm}'],
        // パスワードの強度の判定の辞書 (2 MB ほど) は、セットアップとパスワードの変更でしか使わないので含めない。
        globIgnores: ['**/zxcvbn-*.js'],
      },
      manifest: {
        name: 'Kotatsu',
        short_name: 'Kotatsu',
        description: 'テレビの予約、録画、視聴をまとめるアプリ',
        lang: 'ja',
        // マニフェストの URL から解決させ、Vite の base に置いても同じ場所を指すようにする (#832)。
        start_url: '.',
        scope: '.',
        display: 'standalone',
        theme_color: '#ff7407',
        background_color: '#fbf7ef',
        icons: [
          { src: 'icons/icon-192.png', sizes: '192x192', type: 'image/png' },
          { src: 'icons/icon-512.png', sizes: '512x512', type: 'image/png' },
          {
            src: 'icons/icon-maskable-512.png',
            sizes: '512x512',
            type: 'image/png',
            purpose: 'maskable',
          },
        ],
      },
    }),
  ]),
  worker: {
    rollupOptions: {
      output: {
        entryFileNames: `${workerDirectory}/[name]-[hash].js`,
      },
    },
  },
  html: {
    // tenban が index.html を配信するたびに、リクエストごとの nonce に置き換える (設計書 10.4)。
    cspNonce: '__KOTATSU_CSP_NONCE__',
  },
  build: {
    outDir: '../backend/internal/web/webui/dist/app',
    emptyOutDir: true,
    // CSP の font-src は 'self' だけなので、小さいフォントも data: URL にせず、ファイルのまま配信する。
    assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf)$/.test(file) ? false : undefined),
    rollupOptions: {
      output: {
        // vendor/mpeg2toh264 の worker はビルド済みなので、Vite は worker ではなくファイルとして扱う。
        assetFileNames: ({ names }) =>
          `${names.some((name) => /^worker-.*\.js$/.test(name)) ? workerDirectory : 'assets'}/[name]-[hash][extname]`,
      },
    },
  },
  server: {
    https: devServerHttps,
    // デモは、画面のクエリの本文を、Go のバイナリに埋め込む対応表から読む (src/demo/documents.ts)。frontend/ の外にあるので、許可しておく。
    fs: { allow: ['.', '../backend/internal/web/graph/persisted'] },
    // 開発中は、API を手元の tenban にプロキシする。compose.yaml と同じく、KOTATSU_DEV_PORT でポートを変えられる。
    // Host は書き換えない。tenban は、Host から求めたオリジンと Origin を比較して /internal/auth/* の CSRF を防ぎ、
    // OIDC のリダイレクト URI も Host から作る。文字列で書くと changeOrigin が有効になり、どちらも食い違う。
    // https で配信するときは、X-Forwarded-Proto (xfwd) を付け、tenban に https のオリジンと Cookie の Secure を使わせる。
    proxy: {
      // 画面がセッションの Cookie で使う端点 (GraphQL、ログイン、映像、画像、#1605) をプロキシする。
      // 実況のコメントのプロキシ (/internal/media/jikkyo/*/ws) は WebSocket なので、ws もプロキシする。
      // 映像、録画の画像、ロゴもプロキシし、開発サーバーだけで画面のすべてを確認できるようにする。
      '/internal/': {
        target: devAPI,
        changeOrigin: false,
        xfwd: devForwarded,
        ws: true,
        configure: closeUpstreamOnAbort,
      },
      // ブラウザ以外から叩く端点 (EPGStation 互換の API、予約の iCalendar、IPTV、署名付き URL の配信、#1605) も、
      // 開発サーバーから確認できるようにする。
      '/api': {
        target: devAPI,
        changeOrigin: false,
        xfwd: devForwarded,
        configure: closeUpstreamOnAbort,
      },
      // MCP のクライアントにトークンを発行する認可サーバー (#963) も、開発サーバーから確認できるようにする。
      '/oauth': { target: devAPI, changeOrigin: false, xfwd: devForwarded },
      '/.well-known': { target: devAPI, changeOrigin: false, xfwd: devForwarded },
      // MCP サーバー (#964) も、開発サーバーから確認できるようにする。
      '/mcp': {
        target: devAPI,
        changeOrigin: false,
        xfwd: devForwarded,
        configure: closeUpstreamOnAbort,
      },
    },
  },
  fmt: {
    singleQuote: true,
    // vendor/ は、上流のソースからビルドした成果物なので、整形しない (scripts/build-mpeg2toh264.sh)。
    ignorePatterns: [
      'src/routeTree.gen.ts',
      // internal/cmd/printenclosed が出力する (mise run //backend:generate)。
      'src/futon/enclosedCharacters.gen.ts',
      'schema.graphql',
      '**/__generated__/**',
      'vendor/**',
    ],
  },
  lint: {
    ignorePatterns: [
      'src/routeTree.gen.ts',
      'dist/**',
      'storybook-static/**',
      '**/__generated__/**',
      'vendor/**',
    ],
    options: {
      typeAware: true,
      typeCheck: true,
    },
    // React と jsx-a11y のルールも見る (#2626)。既定のプラグイン (typescript、unicorn、oxc) も並べる。plugins を書くと、既定を置き換えるため。
    plugins: ['typescript', 'unicorn', 'oxc', 'react', 'jsx-a11y'],
    // 指摘を CI で落とす。既定では警告に留まり、vp check が通ってしまうため。
    categories: { correctness: 'error' },
    rules: {
      // role を付けた要素を、意味の同じ HTML の要素に替えるよう勧めるルールは使わない (#2626)。
      // 読み込み中や結果の件数を伝える表示の role="status" を <output> (計算の結果を出す要素) に、SVG やアイコンの role="img" を <img> に替えることになり、
      // 今の書き方と合わないため。
      'jsx-a11y/prefer-tag-over-role': 'off',
      // useLazyLoadQuery は、ErrorBoundary が戻したときに読み直す relay/useLazyLoadQuery を使う。
      'no-restricted-imports': [
        'error',
        {
          paths: [
            {
              name: 'react-relay',
              importNames: ['useLazyLoadQuery'],
              message: 'Use useLazyLoadQuery from src/relay/useLazyLoadQuery instead.',
            },
          ],
        },
      ],
    },
    overrides: [
      {
        files: ['src/relay/useLazyLoadQuery.ts'],
        rules: { 'no-restricted-imports': 'off' },
      },
    ],
  },
  test: {
    include: ['src/**/*.test.{ts,tsx}'],
    environment: 'jsdom',
    setupFiles: ['src/test/setup.ts'],
    // 画面を描くテストは、並べて走らせて重いと、既定の 5 秒を超えることがある。テストごとに上限を書くと、--testTimeout で延ばせなくなるので、ここで決める。
    testTimeout: 20_000,
    // カバレッジは --coverage を付けたとき (mise run //frontend:test:coverage) だけ計測する。
    // 生成物、テスト、Storybook、デモ、テスト用の補助は数えない。
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: [
        'src/**/*.test.{ts,tsx}',
        'src/**/*.stories.tsx',
        'src/**/__generated__/**',
        'src/**/*.gen.ts',
        'src/demo/**',
        'src/storybook/**',
        'src/test/**',
      ],
      reporter: ['text-summary', 'json-summary', 'html'],
      reportsDirectory: 'coverage',
    },
  },
}));
