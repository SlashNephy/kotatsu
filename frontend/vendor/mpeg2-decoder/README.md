# MPEG-2 のデコーダ

ブラウザ内でデコードする経路（設計書 7.2）で使う、放送の映像（MPEG-2）のデコーダです。Rust で書き、WebAssembly にビルドして使います。

PES を 1 つずつ渡すと、ピクチャに分けてデコードし、表示の順にフレームを返します。
受け付けるのは Main Profile の 4:2:0 だけです（大きさは 1920×1152 まで）。スレッドは使いません（`crossOriginIsolated`が要らないようにするため）。

## ソースの取り込み元

ヘッダーの解析とデコードの処理（`src/bitreader.rs`と`src/mpeg2/`）とテストの映像（`testdata/`）は、[otya128/mpeg2toh264](https://github.com/otya128/mpeg2toh264)のフォークのsoraneoumi/mpeg2toh264から取り込みました（commit [`ee8e1da`](https://github.com/tsukumijima/mpeg2toh264/commit/ee8e1da59d76f17fc540a9440ceb0e83bddfa02d)、MIT）。
取り込んだ範囲を書いたのは、otyaさん、SoraneOumiさん、libratechwさん、tsukumiさんです（フォークのコミットの履歴から）。
フォークのリポジトリは見られなくなったので、上流は追わず、ここのソースを直接修正します。
取り込んだ後に、動きベクトルを持つイントラのマクロブロック（`concealment_motion_vectors`）の読み方と、壊れたスライスで後回しにしたマクロブロックの扱いを修正しました。
逆DCT（`src/mpeg2/decode/idct.rs`）は、誤差が積もらないように単精度の浮動小数点で書き直しました。closed GOPの先頭のBフレームも出すようにしました。
ピクチャへの分割と PTS の対応付け（`src/access_unit.rs`）、ストリームのデコード（`src/video.rs`）、JavaScript の API（`src/bindings.rs`）は、Kotatsu で書いたものです。

## ビルド

ソースを変えたら、テストを流してからビルドし直し、`dist/`と`../../public/mpeg2-decoder/`も一緒にコミットしてください。

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder:check
```

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder
```

同じソースからは同じファイルができるので、CI はビルドし直したものとここのファイルに差分がないことを確認します。

| ファイル | 内容 |
| --- | --- |
| `src/`、`tests/`、`testdata/` | デコーダのソースと、テスト |
| `LICENSE` | 取り込んだコードのライセンス（MIT） |
| `LICENSE-third-party` | WebAssembly に入る、Rust の標準ライブラリなどのライセンス |
| `dist/` | `@kotatsu/mpeg2-decoder`。WebAssembly を読み込む JavaScript と、その型（wasm-bindgen が作ります） |
| `../../public/mpeg2-decoder/decoder.wasm` | デコーダの WebAssembly。明示的な URL で配信します |
