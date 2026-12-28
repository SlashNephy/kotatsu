#!/usr/bin/env bash
# ベンチマークに使う合成の 1080i (59.94 フィールド/秒、TFF) の MPEG-2 のストリームを、.work/media/ に作る。作ってあるものは作り直さない。
#
# ビットレートは放送の上限に近い。動く雑音を足し、係数の多い、放送より重い映像にする。
# 1440 は、放送が使う符号化の道具 (alternate scan、intra VLC、非線形の量子化、10 ビットの DC) も使う。
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
media="$here/.work/media"
mkdir -p "$media"

# encode <名前> <絵柄> <幅> <SAR> <ビットレート> [エンコーダの引数...]
encode() {
  local name="$1" source="$2" width="$3" sar="$4" bitrate="$5"
  shift 5
  local out="$media/$name.m2v"
  if [ -f "$out" ]; then return; fi
  ffmpeg -hide_banner -loglevel error -y -fflags +bitexact \
    -f lavfi -i "$source=s=1920x1080:r=60000/1001,noise=alls=12:allf=t:all_seed=1516,format=yuv420p" \
    -t 5 -vf "scale=$width:1080,tinterlace=interleave_top,setfield=tff,setsar=$sar" \
    -c:v mpeg2video -flags +bitexact+ilme+ildct -b:v "$bitrate" -maxrate 24M -bufsize 9781248 \
    -g 15 -bf 2 -color_primaries bt709 -color_trc bt709 -colorspace bt709 "$@" \
    -f mpeg2video "$out.tmp"
  mv "$out.tmp" "$out"
}

encode terrestrial testsrc2 1440 4/3 15M -alternate_scan 1 -intra_vlc 1 -non_linear_quant 1 -qmax 28 -dc 10 &
terrestrial=$!
encode satellite mandelbrot 1920 1 20M &
satellite=$!
# まとめて待つと、失敗しても 0 を返すので、1 つずつ待つ。
wait "$terrestrial"
wait "$satellite"
ls -l "$media"
