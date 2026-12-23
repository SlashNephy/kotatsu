# MPEG-2 のデコーダ

ブラウザ内でデコードする経路（設計書 7.2）で使う、放送の映像（MPEG-2）のデコーダです。Rust で書き、WebAssembly にビルドして使います。

PES を 1 つずつ渡すと、ピクチャに分けてデコードし、表示の順にフレームを返します。
受け付けるのは Main Profile の 4:2:0 だけです（大きさは 1920×1152 まで）。
同じソースから、1 スレッドのものと、複数のスレッドでデコードするものの 2 つをビルドします。複数のスレッドのものは、`crossOriginIsolated`の画面だけで使えます。

## ソースの取り込み元

ヘッダーの解析（`src/mpeg2/headers.rs`）、可変長符号のテーブル（`src/mpeg2/vlc_tables.rs`、`src/mpeg2/constants.rs`）、ビット列の読み取り（`src/bitreader.rs`）、フレームの保持と並べ替え（`src/mpeg2/decode/`の`frame.rs`と`order.rs`）、テストの映像（`testdata/`）は、[otya128/mpeg2toh264](https://github.com/otya128/mpeg2toh264)のフォークのsoraneoumi/mpeg2toh264から取り込みました（commit [`ee8e1da`](https://github.com/tsukumijima/mpeg2toh264/commit/ee8e1da59d76f17fc540a9440ceb0e83bddfa02d)、MIT）。
取り込んだ範囲を書いたのは、otyaさん、SoraneOumiさん、libratechwさん、tsukumiさんです（フォークのコミットの履歴から）。
フォークのリポジトリは見られなくなったので、上流は追わず、ここのソースを直接修正します。
スライスのデコード、逆DCT、予測、ピクチャの組み立て（`src/mpeg2/decode/`の残り）は、Kotatsu で書き直しました。設計は[docs/mpeg2-decoder.md](../../../docs/mpeg2-decoder.md)にあります。
ピクチャへの分割と PTS の対応付け（`src/access_unit.rs`）、ストリームのデコード（`src/video.rs`）、JavaScript の API（`src/bindings.rs`）は、Kotatsu で書いたものです。

## ビルド

ソースを変えたら、テストを流してからビルドし直し、`dist/`と`../../public/mpeg2-decoder/`も一緒にコミットしてください。

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder:check
```

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder
```

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder:threads
```

同じソースからは同じファイルができるので、CI はビルドし直したものとここのファイルに差分がないことを確認します。

| ファイル | 内容 |
| --- | --- |
| `src/`、`tests/`、`testdata/` | デコーダのソースと、テスト |
| `LICENSE` | 取り込んだコードのライセンス（MIT） |
| `LICENSE-third-party` | WebAssembly に入る、Rust の標準ライブラリなどのライセンス |
| `dist/` | `@kotatsu/mpeg2-decoder`。WebAssembly を読み込む JavaScript と、その型（wasm-bindgen が作ります） |
| `dist/threads/` | `@kotatsu/mpeg2-decoder/threads`。複数のスレッドでデコードするもの |
| `../../public/mpeg2-decoder/decoder.wasm` | デコーダの WebAssembly。明示的な URL で配信します |
| `../../public/mpeg2-decoder/threads/decoder.wasm` | 複数のスレッドでデコードするものの WebAssembly |
