#!/usr/bin/env bash
# Go のテストのカバレッジのプロファイルから、合計を Markdown のテーブルで出す (docs/testing.md)。
# 全体の値に加えて、生成コード ("Code generated ... DO NOT EDIT." の行を持つファイル) と、
# 開発用の道具 (internal/cmd、internal/testutil) を除いた、手で書いたコードの値を出す。
# 生成コードはテストで通らないので、全体の値だけでは、手で書いたコードの変化が見えないためである。
#
# 使い方: go-coverage-summary.sh <coverage.out>
#   backend/ で実行する。手で書いたコードだけのプロファイルを <coverage.out> の隣に .hand を付けて書く。
set -euo pipefail

profile="${1:?usage: go-coverage-summary.sh <coverage.out>}"
module="$(go list -m)"
hand="${profile}.hand"

# プロファイルの行は "<モジュール>/<パス>:<位置> ..." の形なので、生成コードのファイルを "<モジュール>/<パス>:" で除く。
generated="$(mktemp)"
trap 'rm -f "$generated"' EXIT
grep -rlE --include='*.go' '^// Code generated .* DO NOT EDIT\.$' . |
  sed -E "s|^\./|${module}/|; s|$|:|" >"$generated"
{
  head -n 1 "$profile"
  tail -n +2 "$profile" | grep -vFf "$generated" | grep -vE "^${module}/internal/(cmd|testutil)/" || true
} >"$hand"

total() {
  go tool cover -func="$1" | awk '/^total:/ { print $NF }'
}

# echo の引数のコマンド置換では、失敗しても set -e で止まらないので、先に変数に入れる。
all="$(total "$profile")"
hand_total="$(total "$hand")"

echo "### Backend coverage"
echo
echo "| Scope | Coverage |"
echo "|---|---:|"
echo "| All statements | ${all} |"
echo "| Hand-written code (excluding generated code, internal/cmd, internal/testutil) | ${hand_total} |"
