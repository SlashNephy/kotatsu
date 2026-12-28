#!/usr/bin/env bash
# PR に、CI のジョブの一覧を 1 件のコメントで書く。次からは同じコメントを書き換え、本文が空なら書かずに、前のコメントを消す。
#
# 使い方: update-pr-comment.sh <マーカー> <本文のファイル>
#   マーカーは、本文の 1 行目の HTML のコメント (<!-- マーカー -->) の名前。前に書いたコメントを探すのに使う。
#   GH_TOKEN、GITHUB_REPOSITORY、PR_NUMBER を環境変数で渡す。
set -euo pipefail

marker="<!-- $1 -->"
body="$2"
comments="repos/$GITHUB_REPOSITORY/issues"

ids="$(MARKER="$marker" gh api --paginate "$comments/$PR_NUMBER/comments" \
  --jq '.[] | select(.user.login == "github-actions[bot]" and (.body | startswith(env.MARKER))) | .id')"
id="${ids%%$'\n'*}"

if [ -s "$body" ]; then
  if [ -n "$id" ]; then
    gh api --silent -X PATCH "$comments/comments/$id" -F body=@"$body"
  else
    gh api --silent "$comments/$PR_NUMBER/comments" -F body=@"$body"
  fi
elif [ -n "$id" ]; then
  gh api --silent -X DELETE "$comments/comments/$id"
fi
