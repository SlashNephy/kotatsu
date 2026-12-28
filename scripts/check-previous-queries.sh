#!/usr/bin/env bash
# 直前のリリースの画面のクエリを、今の GraphQL のスキーマで実行できるかを確認する (#2865、設計書 11.4)。
# ローリング更新の間と、更新の前から開いている画面は、直前のリリースのクエリの ID を送る。スキーマから消えたフィールドがあると、実行できない。
# クエリの変数が使う入力の型も、直前のリリースのスキーマと比較する (#2871)。必須のフィールドを足すなどすると、本文が同じでも変数の値の検証で失敗する。
#
# 使い方: check-previous-queries.sh [タグ]
#   タグを省くと、origin にある最新のリリース (vYYYY.M.N) を使う。リポジトリのどこで実行してもよい。
set -euo pipefail

cd "$(dirname "$0")/.."

tag="${1:-}"
if [[ -z "$tag" ]]; then
  # 途中で読むのをやめると、git が SIGPIPE で落ちることがあるので、最後まで読む。
  tag="$(git ls-remote --tags --refs --sort=-version:refname origin 'v*' |
    awk -F/ '$NF ~ /^v[0-9]+\.[0-9]+\.[0-9]+$/ && !found { print $NF; found = 1 }')"
fi
if [[ -z "$tag" ]]; then
  echo "no release tag found in origin" >&2
  exit 1
fi

if ! git rev-parse --quiet --verify "refs/tags/${tag}^{commit}" >/dev/null; then
  # CI は最新のコミットだけを取り出すので、タグも 1 つのコミットだけを取る。履歴のある手元では、履歴を切らないよう depth を付けない。
  if [[ "$(git rev-parse --is-shallow-repository)" == true ]]; then
    git fetch --quiet --depth=1 origin "refs/tags/${tag}:refs/tags/${tag}"
  else
    git fetch --quiet origin "refs/tags/${tag}:refs/tags/${tag}"
  fi
fi

queries="$(mktemp)"
schema="$(mktemp)"
trap 'rm -f "$queries" "$schema"' EXIT
git show "refs/tags/${tag}:backend/internal/web/graph/persisted/queries.json" > "$queries"
git show "refs/tags/${tag}:frontend/schema.graphql" > "$schema"

echo "checking the queries of $tag"
go -C backend run ./internal/cmd/checkqueries "$queries" "$schema"
