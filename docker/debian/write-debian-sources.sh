#!/bin/sh
# 入れた Debian のパッケージと、そのソースパッケージの名前とバージョンを、タブ区切りで $1 に出力する。
# GPL のソースの入手先として、バージョンを固定して取得できる snapshot.debian.org の URL を添える (設計書の付録 B)。
#
#   write-debian-sources.sh <出力先> [<status.d>]
#
# <status.d> を渡すと、dpkg のデータベースではなく、distroless と同じ形のパッケージの記録 (1 パッケージ 1 ファイル) から一覧を作る。
set -eu

out="$1"
admindir=/var/lib/dpkg
if [ $# -ge 2 ]; then
  # dpkg-query が読めるよう、記録をつないで status のファイルを作る。distroless の記録には Status がないので足す。
  admindir="$(mktemp -d)"
  trap 'rm -rf "$admindir"' EXIT
  for file in "$2"/*; do
    case "$file" in *.md5sums) continue ;; esac
    sed '/^Package:/a Status: install ok installed' "$file"
    echo
  done > "$admindir/status"
fi
{
  printf 'package\tversion\tsource\tsource_version\tsource_url\n'
  dpkg-query --admindir="$admindir" -W -f '${binary:Package}\t${Version}\t${source:Package}\t${source:Version}\n' |
    awk -F '\t' '{ printf "%s\t%s\t%s\t%s\thttps://snapshot.debian.org/package/%s/%s/\n", $1, $2, $3, $4, $3, $4 }'
} > "$out"
