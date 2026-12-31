#!/usr/bin/env bash
# PR で変わったファイルから、CI のどのジョブを走らせるかを決める (#700、#1939)。
# 関係のないジョブを飛ばし、同時に走る CI のジョブを減らして、ランナーの空きを待つ時間を短くする。
#
# 使い方: git diff --name-only <base> <head> | ci-changes.sh
#   変わったファイルを標準入力から 1 行ずつ読み、ジョブごとに走らせるかどうかを name=true|false で出す。
#   codeql は、解析する言語の matrix (JSON の配列) を出す。
#   迷うファイルは走らせる側に倒す。どのジョブにも関係しないと分かっているものだけを、ジョブごとに除く。
#   引数に --all を渡すと、標準入力を読まずに、すべてを走らせる (main への push と手で動かしたとき)。
set -euo pipefail

go=false generate=false web=false deploy=false mpeg2toh264=false mpeg2_decoder=false ffmpeg=false
image=false pnpm_audit=false kube_linter=false mutation=false tuner_servers=false
repeat_go=false repeat_web=false
codeql_actions=false codeql_go=false codeql_js=false codeql_python=false codeql_cpp=false

all() {
  go=true generate=true web=true deploy=true mpeg2toh264=true mpeg2_decoder=true ffmpeg=true
  image=true pnpm_audit=true kube_linter=true mutation=true tuner_servers=true
  repeat_go=true repeat_web=true
  codeql_actions=true codeql_go=true codeql_js=true codeql_python=true codeql_cpp=true
}

if [[ "${1:-}" == --all ]]; then
  all
else
  while IFS= read -r file || [[ -n "$file" ]]; do
    [[ -z "$file" ]] && continue

    case "$file" in
      # ツールのバージョンと CI 自体の変更は、すべてのジョブに関わる。
      mise.toml | mise.lock | .github/workflows/ci.yml | .github/workflows/image.yml | .github/workflows/smoke.yml | .github/actions/* | scripts/ci-changes.sh)
        all
        continue
        ;;
      # Trivy と kube-linter のバージョンは、イメージとマニフェストの検査に関わる。
      mise.scan.toml | mise.scan.lock)
        image=true kube_linter=true
        continue
        ;;
      # ミューテーションテストのツールとスクリプトは、そのジョブだけに関わる。
      backend/mise.mutation.toml | mise.mutation.lock | scripts/list-surviving-mutants.py | scripts/update-pr-comment.sh)
        mutation=true
        [[ "$file" == *.py ]] && codeql_python=true
        continue
        ;;
      # 変えたテストを繰り返し流すスクリプトは、そのジョブだけに関わる。
      scripts/repeat_changed_tests.py | scripts/test_repeat_changed_tests.py)
        repeat_go=true repeat_web=true codeql_python=true
        continue
        ;;
      # 決まりの検査は、いつも走る checks のジョブが使う。checklib は、変えたテストを繰り返し流すスクリプトも使い、そのテストも checks のジョブで流す。check_local.py は手元だけで使い、テストを checks のジョブで流す。
      scripts/check.py | scripts/test_check.py | scripts/check_local.py | scripts/test_check_local.py | scripts/checklib/* | scripts/checks/*)
        [[ "$file" == *.py ]] && codeql_python=true
        continue
        ;;
      # 実物のチューナーサーバーの構成とスクリプトは、それを使うテストだけに関わる。
      docker/tuner-servers/* | scripts/test-tuner-servers.sh)
        tuner_servers=true
        continue
        ;;
      # 設計書の既定値の一覧は、実装の既定値と照合する generate のジョブだけに関わる (#2960)。
      docs/spec.v1.md)
        generate=true
        continue
        ;;
      # 文書と、開発の道具の設定は、どのジョブにも関わらない。
      # 定期の検査 (.github/workflows/scan.yml) だけが使うものも、CI のジョブには関わらない。
      docs/* | *.md | LICENSE | renovate.json5 | .claude/* | .specstory/* | .github/scan/*)
        continue
        ;;
    esac

    # Go のテストと lint。画面 (frontend/) は関わらない。
    # ただし、画面が送る GraphQL の操作 (Relay の生成物) は、Go のテストで深さと複雑度の上限に収まるかを確認する (#2368)。
    case "$file" in
      frontend/src/__generated__/* | frontend/src/*/__generated__/*) go=true ;;
      # 画面の環境 (frontend/mise.<環境>.toml) のロックファイルは、ルートにまとめて置く ([monorepo] lockfile = true)。
      frontend/* | deploy/* | .github/* | mise.mpeg2toh264.lock | mise.demo-stream.lock | mise.wasm-decode-bench.lock) ;;
      *) go=true ;;
    esac

    # 生成物の確認。Go の生成に加え、zxcvbn のバンドルを画面の依存で作るので、その依存にも関わる。
    case "$file" in
      frontend/package.json | frontend/pnpm-lock.yaml | frontend/pnpm-workspace.yaml | frontend/patches/* | frontend/zxcvbn/* | frontend/schema.graphql | frontend/public/icons/* | frontend/mise.toml) generate=true ;;
      # クエリの ID と本文の対応表は、Go の生成ではなく、画面のジョブで作り直して確認する (#2862)。
      backend/internal/web/graph/persisted/*.json) ;;
      frontend/* | deploy/* | .github/* | mise.mpeg2toh264.lock | mise.demo-stream.lock | mise.wasm-decode-bench.lock) ;;
      *) generate=true ;;
    esac

    # 画面。Go の変更は、GraphQL のスキーマが変われば生成した frontend/schema.graphql も変わるので、それで拾う。
    case "$file" in
      # クエリの ID と本文の対応表は、画面のクエリから生成するので、手で書き換えられていないかを画面のジョブで確認する (#2862)。
      frontend/* | backend/internal/web/graph/persisted/*.json) web=true ;;
      backend/* | go.work | go.work.sum | deploy/* | .github/* | \
        scripts/next-version.sh | mise.dev.toml | mise.dev.lock | compose.yaml | docker/* | \
        Dockerfile | .dockerignore | .goreleaser.yaml) ;;
      *) web=true ;;
    esac

    # Helm Chart から生成したマニフェストと、その設定の検査 (kube-linter)。
    case "$file" in
      deploy/*) deploy=true kube_linter=true ;;
    esac

    # mpeg2toh264 のプレイヤーのビルド。
    case "$file" in
      frontend/vendor/mpeg2toh264/* | frontend/public/mpeg2toh264/* | frontend/scripts/build-mpeg2toh264.sh | frontend/mise.mpeg2toh264.toml | mise.mpeg2toh264.lock) mpeg2toh264=true ;;
    esac

    # ブラウザ内でデコードする経路の MPEG-2 のデコーダのテストとビルド。
    case "$file" in
      frontend/vendor/mpeg2-decoder/* | frontend/public/mpeg2-decoder/* | frontend/bench/mpeg2-decoder/* | frontend/bench/wasm-decode/page/ts.js | frontend/scripts/build-mpeg2-decoder.sh | frontend/mise.toml | frontend/mise.mpeg2toh264.toml | mise.mpeg2toh264.lock) mpeg2_decoder=true ;;
    esac

    # ブラウザ内でデコードする経路の WASM の FFmpeg のビルド。
    case "$file" in
      frontend/vendor/ffmpeg/* | frontend/public/ffmpeg/* | frontend/scripts/build-ffmpeg.sh) ffmpeg=true ;;
    esac

    # 画面の依存の脆弱性 (pnpm audit)。依存を変えたときだけ見る。新しく公表された勧告は、定期の検査が見つける。
    case "$file" in
      frontend/package.json | frontend/pnpm-lock.yaml | frontend/pnpm-workspace.yaml) pnpm_audit=true ;;
    esac

    # ミューテーションテスト。対象は scripts/list-surviving-mutants.py の TARGETS と揃える。
    case "$file" in
      *_test.go | *_enum.go | *_gen.go) ;;
      backend/internal/domain/*.go | backend/internal/usecase/assign/*.go | backend/internal/usecase/rule/*.go) mutation=true ;;
    esac

    # 変えたテストの繰り返し (#3457)。対象は scripts/repeat_changed_tests.py の GO_FILE と WEB_FILE と揃える。
    case "$file" in
      backend/*_test.go) repeat_go=true ;;
      frontend/src/*.test.ts | frontend/src/*.test.tsx) repeat_web=true ;;
    esac

    # 実物のチューナーサーバーに向けるテスト (#2966)。クライアントと、放送波の代わりの TS を流すモックのアンテナに関わる。
    case "$file" in
      backend/internal/infra/mirakurun/* | backend/internal/domain/tunerserver/* | backend/internal/cmd/fakeantenna/* | \
        backend/scripts/testts/* | backend/testdata/ts/test.ts) tuner_servers=true ;;
    esac

    # CodeQL で解析する言語。
    case "$file" in
      .github/*) codeql_actions=true ;;
      backend/internal/web/graph/persisted/*.json) ;;
      backend/* | go.work | go.work.sum) codeql_go=true ;;
    esac
    case "$file" in
      *.py) codeql_python=true ;;
      *.c | *.h | *.cc | *.cpp) codeql_cpp=true ;;
      frontend/*) codeql_js=true ;;
    esac
  done
fi

# イメージは、Go のバイナリと画面を埋め込むので、どちらかが変わったら作る。
if [[ "$go" == true || "$web" == true ]]; then
  image=true
fi

# 言語ごとの matrix。build-mode は、CodeQL の default setup で動かしていたときと揃える (設計書 11.1)。
codeql=()
[[ "$codeql_actions" == true ]] && codeql+=('{"language":"actions","build-mode":"none"}')
[[ "$codeql_cpp" == true ]] && codeql+=('{"language":"c-cpp","build-mode":"none"}')
[[ "$codeql_go" == true ]] && codeql+=('{"language":"go","build-mode":"manual"}')
[[ "$codeql_js" == true ]] && codeql+=('{"language":"javascript-typescript","build-mode":"none"}')
[[ "$codeql_python" == true ]] && codeql+=('{"language":"python","build-mode":"none"}')

echo "go=$go"
echo "generate=$generate"
echo "web=$web"
echo "deploy=$deploy"
echo "mpeg2toh264=$mpeg2toh264"
echo "mpeg2-decoder=$mpeg2_decoder"
echo "ffmpeg=$ffmpeg"
echo "image=$image"
echo "pnpm-audit=$pnpm_audit"
echo "kube-linter=$kube_linter"
echo "mutation=$mutation"
echo "tuner-servers=$tuner_servers"
echo "repeat-go=$repeat_go"
echo "repeat-web=$repeat_web"
echo "codeql=[$(IFS=,; echo "${codeql[*]}")]"
