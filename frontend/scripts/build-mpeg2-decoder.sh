#!/usr/bin/env bash
# ブラウザ内でデコードする経路 (設計書 7.2) の MPEG-2 の映像のデコーダを、frontend/vendor/mpeg2-decoder のソースから WebAssembly にビルドし、
# frontend に置く。
#
# ビルドには、mise.mpeg2toh264.toml で固定した Rust と wasm-bindgen を使う (変換のプレイヤーと同じ)。
# 同じソースからは同じものができるので、CI は、ビルドし直したものとリポジトリのものに差分がないことを確認する。
#
# 置くもの (複数のスレッド用は、--threads を付けたとき):
#   frontend/vendor/mpeg2-decoder/dist/decoder.js、decoder.d.ts  wasm-bindgen が作る、WASM を読み込む JS とその型
#   frontend/public/mpeg2-decoder/decoder.wasm            デコーダの WebAssembly。明示的な URL で配信する
#   frontend/vendor/mpeg2-decoder/dist/threads/、frontend/public/mpeg2-decoder/threads/  複数のスレッド用の、同じ 3 つ
#
# --threads を付けると、共有メモリを使い、複数のスレッドでデコードするものを組む (docs/mpeg2-decoder.md の「WebAssemblyの組み方」)。
#
# 引数に出力先を渡すと、リポジトリに置いたものは変えず、decoder.js と decoder.wasm をそこに出力する (bench/mpeg2-decoder で比較するため)。
# 出力先の後の引数は、cargo build に渡す。
#   build-mpeg2-decoder.sh [--threads] [出力先 [cargo build の引数...]]
set -euo pipefail

threads=""
if [[ "${1:-}" == --threads ]]; then
  threads=1
  shift
fi
out=""
if (($# > 0)); then
  case "$1" in
    /*) out="$1" ;;
    *) out="$PWD/$1" ;;
  esac
  shift
fi

frontend="$(cd "$(dirname "$0")/.." && pwd)"
crate="$frontend/vendor/mpeg2-decoder"
public="$frontend/public/mpeg2-decoder"

# ~/.cargo/bin に別のバージョンの wasm-bindgen があると、そちらが先に見つかってしまうので、mise で固定したものを先に置く。
if command -v mise >/dev/null 2>&1; then
  PATH="$(mise where github:wasm-bindgen/wasm-bindgen):$PATH"
fi
wanted="$(sed -n '/^name = "wasm-bindgen"$/,/^version/s/^version = "\(.*\)"/\1/p' "$crate/Cargo.lock")"
have="$(wasm-bindgen --version | awk '{print $2}')"
if [[ "$wanted" != "$have" ]]; then
  echo "wasm-bindgen CLI is $have but the crate is $wanted; they must match" >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# Rust は、パニックのメッセージなどにソースの絶対パスを埋め込むので、どこでビルドしても同じパスにする。
# RUSTFLAGS で渡すと、.cargo/config.toml の rustflags (simd128 など) が使われなくなるので、--config で足す。
cargo_home="${CARGO_HOME:-$HOME/.cargo}"
unset RUSTFLAGS CARGO_ENCODED_RUSTFLAGS
# 標準ライブラリのソース (rust-src) があると、rustc は標準ライブラリのパスを、手元のソースのパスに書き換える。
# 組む端末によらず同じものになり、手元のパスも残らないよう、ソースがないときのパスに戻す。
sysroot="$(cd "$crate" && rustc --print sysroot)"
commit="$(cd "$crate" && rustc -vV | sed -n 's/^commit-hash: //p')"
rustflags=(
  "--remap-path-prefix=$crate=/mpeg2-decoder"
  "--remap-path-prefix=$cargo_home=/cargo"
  "--remap-path-prefix=$sysroot/lib/rustlib/src/rust=/rustc/$commit"
)
if [[ -n "$threads" ]]; then
  # 配布されている標準ライブラリは、共有メモリに対応していない。固定した Rust に付いてくるソースから、対応するものに組み直す。
  # 組み直す機能 (build-std) は nightly の Rust だけのものなので、RUSTC_BOOTSTRAP で使えるようにする。
  export RUSTC_BOOTSTRAP=1
  rustflags+=(
    "-Ctarget-feature=+atomics"
    "-Clink-arg=--shared-memory"
    "-Clink-arg=--import-memory"
    # 共有メモリは、上限を決めて予約する。壊れた入力の検査での最大 (96 MiB) に余裕を足した大きさ。
    "-Clink-arg=--max-memory=268435456"
    # ワーカーごとのスタックとスレッドローカルの領域を、wasm-bindgen が用意するために使う。
    "-Clink-arg=--export=__heap_base"
    "-Clink-arg=--export=__wasm_init_tls"
    "-Clink-arg=--export=__tls_size"
    "-Clink-arg=--export=__tls_align"
    "-Clink-arg=--export=__tls_base"
  )
  set -- -Zbuild-std=std,panic_abort "$@"
fi
flags="$(printf '"%s",' "${rustflags[@]}")"
(
  cd "$crate"
  cargo build --locked --release --lib --target wasm32-unknown-unknown --target-dir "$work/target" "$@" \
    --config "target.wasm32-unknown-unknown.rustflags=[${flags%,}]"
)
# WASM は明示的な URL で読み込むので、JS の隣にあるものとして読み込む既定の処理は出させない。
wasm-bindgen --target web --omit-default-module-path --out-name decoder --out-dir "$work/out" \
  "$work/target/wasm32-unknown-unknown/release/kotatsu_mpeg2_decoder.wasm"

if [[ -n "$out" ]]; then
  mkdir -p "$out"
  cp "$work/out/decoder.js" "$out/decoder.js"
  cp "$work/out/decoder_bg.wasm" "$out/decoder.wasm"
  exit
fi

dist="$crate/dist"
if [[ -n "$threads" ]]; then
  dist+=/threads
  public+=/threads
fi
mkdir -p "$dist" "$public"
cp "$work/out/decoder.js" "$work/out/decoder.d.ts" "$dist/"
cp "$work/out/decoder_bg.wasm" "$public/decoder.wasm"
# ビルドした環境によらず、同じ権限で置く。
chmod 644 "$public/decoder.wasm"
