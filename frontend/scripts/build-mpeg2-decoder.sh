#!/usr/bin/env bash
# ブラウザ内でデコードする経路 (設計書 7.2) の MPEG-2 の映像のデコーダを、frontend/vendor/mpeg2-decoder のソースから WebAssembly にビルドし、
# frontend に置く。
#
# ビルドには、mise.mpeg2toh264.toml で固定した Rust と wasm-bindgen を使う (変換のプレイヤーと同じ)。
# 同じソースからは同じものができるので、CI は、ビルドし直したものとリポジトリのものに差分がないことを確認する。
#
# 置くもの:
#   frontend/vendor/mpeg2-decoder/dist/decoder.js、decoder.d.ts  wasm-bindgen が作る、WASM を読み込む JS とその型
#   frontend/public/mpeg2-decoder/decoder.wasm            デコーダの WebAssembly。明示的な URL で配信する
#
# 引数に出力先を渡すと、リポジトリに置いたものは変えず、decoder.js と decoder.wasm をそこに出力する (bench/mpeg2-decoder で比較するため)。
# 出力先の後の引数は、cargo build に渡す。
#   build-mpeg2-decoder.sh [出力先 [cargo build の引数...]]
set -euo pipefail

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
(
  cd "$crate"
  cargo build --locked --release --lib --target wasm32-unknown-unknown --target-dir "$work/target" "$@" \
    --config "target.wasm32-unknown-unknown.rustflags=[\"--remap-path-prefix=$crate=/mpeg2-decoder\", \"--remap-path-prefix=$cargo_home=/cargo\"]"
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

mkdir -p "$crate/dist" "$public"
cp "$work/out/decoder.js" "$work/out/decoder.d.ts" "$crate/dist/"
cp "$work/out/decoder_bg.wasm" "$public/decoder.wasm"
# ビルドした環境によらず、同じ権限で置く。
chmod 644 "$public/decoder.wasm"
