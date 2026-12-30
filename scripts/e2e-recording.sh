#!/usr/bin/env bash
# 録画中に mikan を入れ替える場面を、neko と複数の mikan を別のプロセスで立てて確認する (#2195、docs/testing.md)。
# 引き継ぎの瞬間に録画設定を読めない場面、古いバイナリの mikan と新しいスキーマの DB が重なる場面、録っている mikan が落ちる場面、
# 予定の終わりをまたいで DB のエラーが続く場面、予定の開始の前で待っている mikan を止める場面、
# 録っている番組が放送中に別のイベントに差し替わる場面 (番組の開始から差し替わる場面を含む)、録っている終わりの未定なニュースの後に
# 番組表が組み直される場面、録画の完了を確定した直後に DB との接続が切れる場面、
# 録っている mikan が落ちた後に予約を消す場面、
# 作品に結びついた番組と同じ時刻に始まる時刻予約を録る場面、延長して録っている mikan を止める場面、
# 延長した録画が後ろの優先度の高い予約にチューナーを譲る場面、録画中にストリームが切れる場面、
# 優先度を上げて開き直した直後に前のストリームが切れる場面、
# 延長した録画の番組が別のサービスへリレーする場面、
# 毎日同じ番組名で流れる番組をルールで録る場面、
# 録り始めた後に番組が繰り下がる場面、翌日へ動く場面、
# 延長した録画が後ろの予約のチューナーを使い続ける場面を流す。
#
# 使い方: KOTATSU_DATABASE_URL=postgres://.../postgres scripts/e2e-recording.sh [e2erecording の引数...]
# KOTATSU_DATABASE_URL には、DB を作り直せるユーザーで接続する。場面ごとに kotatsu_e2e_* の DB を作り直す。
# 先に mise run build で ./bin/kotatsu を作っておく。
set -euo pipefail

cd "$(dirname "$0")/.."

: "${KOTATSU_DATABASE_URL:?KOTATSU_DATABASE_URL must point to a PostgreSQL where databases can be created}"
work="$(mktemp -d)"
cleanup() {
  if [ "${KOTATSU_E2E_KEEP:-}" = "" ]; then
    rm -rf "$work"
  fi
}
trap cleanup EXIT

# 作業フォルダの外では、mise が別のバージョンの Go を選ぶので、古いバイナリも、リポジトリで選んだ Go で作る。
goroot="$(go env GOROOT)"

# 古いバイナリは、作業ツリーのソース (コミットしていない変更を含む) から、最新のマイグレーションを外して作る。
# 最新のマイグレーションを知らないほかは、同じバイナリである。
mkdir -p "$work/old"
git ls-files -z --cached --others --exclude-standard -- backend | tar --null -T - -c | tar -x -C "$work/old"
latest="$(find "$work/old/backend/db/migrations" -name '*.sql' | sort | tail -n 1)"
rm "$latest"
GOROOT="$goroot" GOTOOLCHAIN=local "$goroot/bin/go" -C "$work/old/backend" build -trimpath -o "$work/kotatsu-old" ./cmd/kotatsu

go -C backend build -o "$work/e2erecording" ./internal/cmd/e2erecording
status=0
"$work/e2erecording" -kotatsu ./bin/kotatsu -old-kotatsu "$work/kotatsu-old" -ts backend/testdata/ts/test.ts -work "$work/runs" "$@" || status=$?
if [ "$status" -ne 0 ]; then
  for log in "$work"/runs/*/*.log; do
    [ -f "$log" ] || continue
    echo "--- $log (tail) ---" >&2
    tail -n 50 "$log" >&2
  done
fi
exit "$status"
