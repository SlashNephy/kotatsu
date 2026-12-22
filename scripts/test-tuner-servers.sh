#!/usr/bin/env bash
# 実物のチューナーサーバー (Mirakurun、mirakc、Mahiron) を Docker で起動し、Kotatsu のクライアントのテストを向ける (#2966、docs/testing.md)。
# 放送波は使わず、合成した TS を internal/cmd/fakeantenna から流す。構成とイメージのバージョンは docker/tuner-servers/compose.yaml にある。
#
# 使い方: scripts/test-tuner-servers.sh [go test の引数...]
# KOTATSU_TEST_KEEP=1 を渡すと、終わってもコンテナを消さない。
set -euo pipefail

cd "$(dirname "$0")/.."

work="$(mktemp -d)"
export FAKEANTENNA="$work/fakeantenna"
compose=(docker compose -f docker/tuner-servers/compose.yaml)
cleanup() {
  status=$?
  if [ "$status" -ne 0 ]; then
    "${compose[@]}" logs --no-color --tail 100 >&2 || true
  fi
  if [ "${KOTATSU_TEST_KEEP:-}" = "" ]; then
    "${compose[@]}" down --volumes || true
    rm -rf "$work"
  fi
  exit "$status"
}
trap cleanup EXIT

# コンテナの中で動かすので、C のライブラリに依らないバイナリにする。
CGO_ENABLED=0 GOOS=linux go -C backend build -trimpath -o "$FAKEANTENNA" ./internal/cmd/fakeantenna
"${compose[@]}" up --detach --build --wait

# 手元のほかのサーバーと重ならないよう、ポートは Docker に選ばせる。
url() {
  local address
  address="$("${compose[@]}" port "$1" "$2")"
  echo "http://$address"
}
KOTATSU_TEST_ANTENNA_URL="$(url antenna 8000)"
KOTATSU_TEST_MIRAKURUN_URL="$(url mirakurun 40772)"
KOTATSU_TEST_MIRAKC_URL="$(url mirakc 40772)"
KOTATSU_TEST_MAHIRON_URL="$(url mahiron 40772)"
export KOTATSU_TEST_ANTENNA_URL KOTATSU_TEST_MIRAKURUN_URL KOTATSU_TEST_MIRAKC_URL KOTATSU_TEST_MAHIRON_URL

# サーバーの状態は流すたびに変わるので、前の結果を使い回さない。
go -C backend test -count=1 -tags tunerserver -v -run '^TestRealServer$' "$@" ./internal/infra/mirakurun/
