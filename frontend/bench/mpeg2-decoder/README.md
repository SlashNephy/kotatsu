# MPEG-2のデコーダの検査とベンチマーク

ブラウザ内でデコードする経路のMPEG-2のデコーダを、配信するWebAssemblyのままNode.jsで検査し、計測する道具です。
目標と設計は[docs/mpeg2-decoder.md](../../../docs/mpeg2-decoder.md)にあります。

| 道具              | 確認すること                                                                    |
| ----------------- | ------------------------------------------------------------------------------- |
| `conformance.mjs` | ISO/IEC 13818-4のストリームなどを、参照デコーダと同じフレームにデコードできるか |
| `robustness.mjs`  | 壊れたデータで、異常終了したり止まらなくなったりしないか                        |
| `bench.mjs`       | 速さ、精度、パケットが欠けたときの画質、大きさが、目標に届いているか            |

ストリーム、参照デコーダ、作った映像は`.work/`に置きます（gitには入りません）。

## 準備

ISOが公開しているストリーム（約63 MB）と参照デコーダのソースを取得し、参照デコーダを組みます。Cのコンパイラを使います。
取得したものは`streams.json`のSHA-256と一致するかを確認します。

```bash
mise run //frontend:mpeg2-bench:fetch
```

ベンチマークには合成した1080iの映像も要ります。

```bash
MISE_ENV=wasm-decode-bench mise -C frontend install
```

```bash
MISE_ENV=wasm-decode-bench mise run //frontend:mpeg2-bench:media
```

## ベンチマーク

```bash
mise run //frontend:mpeg2-bench
```

配信するデコーダとFFmpegを並べて計測し、最後に目標（`limits.mjs`）と比較した結果を出します。40秒ほどかかります。
計測の間はほかの重い処理を止めてください。速さは端末で変わるので、値そのものではなくFFmpegとの比を見ます。

放送を録ったファイルも計測できます。適合性の試験は省きます。

```bash
mise run //frontend:mpeg2-bench --file 録画.ts
```

変更したデコーダを、配信するものを置き換えずに計測するときは、別のフォルダに組んで渡します。

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-decoder bench/mpeg2-decoder/.work/build
```

```bash
mise run //frontend:mpeg2-bench --build bench/mpeg2-decoder/.work/build
```

複数のスレッドでデコードするものは、組んでから渡します。4スレッドで計測し、配信するもの（1スレッド）との比を出します。

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-bench:threaded
```

```bash
mise run //frontend:mpeg2-bench --threaded bench/mpeg2-decoder/.work/threaded
```

## 適合性の試験

```bash
mise run //frontend:mpeg2-bench:conformance
```

フレームの数、大きさ、走査、PTS、色の行列を、別に書いたヘッダーの解析（`lib/bitstream.mjs`）の結果と比較し、画素を参照デコーダ（倍精度の逆DCT）の出力と比較します。
FFmpegの結果も並べて出しますが、合否には含めません。`--decoder builtin`で1つに絞れます。

合格の線は`limits.mjs`にあります。線に届かないストリームは、理由と、今より悪くならないための線を`known.json`に書きます。今あるのは、対象外にしたMPEG-1の9本だけです。
次のどれかに当たると、試験は失敗します。

- `known.json`にないストリームが合格の線に届かない
- `known.json`にあるストリームが書いてある線より悪くなった
- `known.json`にあるストリームが合格の線に届いた（直ったので、`known.json`から消します）

## 壊れた入力の検査

```bash
mise run //frontend:mpeg2-bench:robustness
```

パケットの欠落、ビットの反転、ヘッダーの書き換え、切り取り、つなぎ替え、でたらめなデータの挿入を、種から決まる乱数で行います。
失敗すると、ストリーム、壊し方、種を出力します。`--only`、`--seed`、`--rounds 1`で、同じ場面だけを流せます。

整数のオーバーフローを検出するビルドでも流せます。配信するビルドでは、オーバーフローが起きても値が折り返すだけで、気づけないためです。

```bash
MISE_ENV=mpeg2toh264 mise run //frontend:mpeg2-bench:checked
```

```bash
mise run //frontend:mpeg2-bench:robustness --build bench/mpeg2-decoder/.work/checked
```

## 複数のスレッドでの検査

適合性の試験と壊れた入力の検査は、どちらも`--threads`でスレッドの数を渡せます。`--threads`を付けて組んだもの（`mpeg2-bench:threaded`）が要ります。
壊れた入力の検査では、配信するもの（1スレッド）と出力が1ビットも違わないことも確認します。

```bash
mise run //frontend:mpeg2-bench:conformance --decoder builtin --build bench/mpeg2-decoder/.work/threaded --threads 4
```

```bash
mise run //frontend:mpeg2-bench:robustness --build bench/mpeg2-decoder/.work/threaded --threads 4
```
