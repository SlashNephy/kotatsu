#!/usr/bin/env python3
"""PR で変えた Go のコードに小さな変異を加え、テストが落ちなかったものを一覧に出す (#2963、docs/testing.md)。

使い方: scripts/list-surviving-mutants.py <比較の元のコミット> [コメントの出力先]

変異を加えてテストを流すのは gremlins で、比較の元のコミットから HEAD までに変えた行だけを対象にする。
対象は、判断のコードを持つ TARGETS のパッケージに絞る。変異の数だけテストを流すので、広げると終わらない。
同じパッケージに DB を使うテストもあるので、KOTATSU_TEST_DATABASE_URL に PostgreSQL の接続先を渡す。
一覧は標準出力に出し、GITHUB_STEP_SUMMARY があればジョブの要約にも書く。
出力先を渡すと、PR に書くコメントの本文を短くまとめ、そのファイルに書く。一覧が空なら、空のファイルにする。

動きの変わらない変異もあるので、割合を合格の条件にはしない。見つけても、gremlins が失敗しても、時間切れでも、終了コードは 0 にする。
失敗と時間切れは、見逃しがなかったのと見分けられるよう、一覧に書く。終了コードが 0 以外になるのは、差分を読めなかったときだけ。
"""

import os
import re
import signal
import subprocess
import sys
import tempfile
from pathlib import Path
from typing import NamedTuple

ROOT = Path(__file__).resolve().parent.parent
# 対象のフォルダ (backend/ から)。変えたら scripts/ci-changes.sh の mutation も変える
TARGETS = ("internal/domain/", "internal/usecase/assign/", "internal/usecase/rule/")
GENERATED = re.compile(r"(_test|_enum|_gen)\.go$")
# 全体の時間の上限 (秒)。超えたら、そこまでに見つけたものを出す
TIME_LIMIT = 10 * 60
# 同時に流すテストの数の上限。DB の接続の上限に当たって落ちたテストを、変異を検出したと数えないよう、//backend:test と揃える
MAX_WORKERS = 4
# PR のコメントに出す件数の上限。全件はジョブの要約に出す
MAX_COMMENT_MUTANTS = 10

# gremlins は、途中で止めると JSON の報告を書かないので、変異ごとに出る行を読む
STATUS = re.compile(r"^\s*(LIVED|KILLED|NOT COVERED|TIMED OUT|RUN TIMED OUT|NOT VIABLE|ERRORED|FLAKY|SKIPPED) \w+ at \S+?:(\d+):\d+ \[([^:\]]+):")
CHANGED = re.compile(r"^\s*([-+])\t(.*)$")


class Mutant(NamedTuple):
    path: str
    line: int
    before: str
    after: str


def changed_packages(base: str) -> list[str]:
    """base から HEAD までに変えた Go のファイルのうち、TARGETS にあるもののパッケージを返す。"""
    out = subprocess.run(
        ["git", "-C", str(ROOT / "backend"), "diff", "--name-only", "--relative", "--diff-filter=d", base, "HEAD", "--", *TARGETS],
        check=True, capture_output=True, text=True,
    ).stdout
    return sorted({"./" + os.path.dirname(path) for path in out.splitlines() if path.endswith(".go") and not GENERATED.search(path)})


def run_gremlins(base: str, packages: list[str]) -> tuple[str, str]:
    """gremlins の出力と、最後まで流せなかった理由 (流せたら空) を返す。"""
    command = [
        "gremlins", "unleash", *packages, "--diff", base, "--workers", str(min(os.cpu_count() or 1, MAX_WORKERS)),
        # 変えた行を通るテストだけを流す。終わらなくなる変異を、テストの長さの下限で打ち切る
        "--test-selection", "--timeout-min", "30s",
        "--invert-logical", "--invert-loopctrl", "--invert-assignments", "--remove-self-assignments",
        "--output-diff-statuses", "l",
    ]
    # gremlins は go.work.sum を書き換えるので、手元で流しても作業ツリーが変わらないよう、終わったら戻す
    go_work_sum = ROOT / "go.work.sum"
    original = go_work_sum.read_bytes()
    with tempfile.TemporaryFile("w+", encoding="utf-8", errors="replace") as output:
        process = subprocess.Popen(command, cwd=ROOT / "backend", stdout=output, stderr=subprocess.STDOUT, start_new_session=True,
                                   env={**os.environ, "NO_COLOR": "1"})
        reason = ""
        try:
            if code := process.wait(timeout=TIME_LIMIT):
                reason = f"gremlins が終了コード {code} で失敗しました。"
        except subprocess.TimeoutExpired:
            reason = f"{TIME_LIMIT // 60} 分で終わらなかったので、途中で止めました。"
        finally:
            # Ctrl-C で止めたときも、gremlins とテストを残さない
            stop(process)
            go_work_sum.write_bytes(original)
        output.seek(0)
        return output.read(), reason


def stop(process: subprocess.Popen) -> None:
    """動いていれば、テストのプロセスも含めて止める。"""
    if process.poll() is not None:
        return
    os.killpg(process.pid, signal.SIGINT)
    try:
        process.wait(timeout=30)
    except subprocess.TimeoutExpired:
        pass
    finally:
        if process.poll() is None:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait()


def parse(output: str) -> list[Mutant]:
    """gremlins の出力から、テストが落ちなかった変異を読む。変異の行の後に、変異の前後の行が - と + で続く。"""
    mutants: list[Mutant] = []
    current: dict[str, str] | None = None
    location = ("", 0)

    def flush() -> None:
        if current is not None:
            mutants.append(Mutant(*location, current.get("-", ""), current.get("+", "")))

    for line in output.splitlines():
        if m := STATUS.match(line):
            flush()
            current = {} if m[1] == "LIVED" else None
            location = (f"backend/{m[3]}", int(m[2]))
        elif current is not None and (m := CHANGED.match(line)):
            current.setdefault(m[1], m[2].strip())
    flush()
    return sorted(mutants)


def code(text: str) -> str:
    """text を、中のバッククォートで切れない Markdown のコードにする。"""
    fence = "`" * (max((len(run) for run in re.findall("`+", text)), default=0) + 1)
    pad = " " if text.startswith("`") or text.endswith("`") else ""
    return f"{fence}{pad}{text}{pad}{fence}"


def items(mutants: list[Mutant]) -> list[str]:
    # 途中で止めると、変異の前後の行が出ていないことがある
    return [f"- {code(f'{m.path}:{m.line}')}" + (f" {code(m.before)} → {code(m.after)}" if m.before and m.after else "") for m in mutants]


def summarize(mutants: list[Mutant], reason: str) -> str:
    """ジョブの要約に書く一覧を返す。"""
    out = ["## テストが落ちなかった変異", ""]
    if reason:
        out += [reason, ""]
    if mutants:
        out += ["変えた行を次のように書き換えても、テストは落ちませんでした。動きの変わらない書き換えも含みます。", "", *items(mutants)]
    elif not reason:
        out.append("ありません。")
    return "\n".join(out) + "\n"


def comment(mutants: list[Mutant], reason: str) -> str:
    """PR に書くコメントの本文を返す。1 行目の HTML のコメントは、書いたコメントを次の実行で探すのに使う。"""
    if not mutants and not reason:
        return ""
    out = ["<!-- list-surviving-mutants -->"]
    if mutants:
        out += ["変えた行を次のように書き換えても、テストは落ちませんでした。動きの変わらない書き換えも含みます。", "", *items(mutants[:MAX_COMMENT_MUTANTS])]
        if len(mutants) > MAX_COMMENT_MUTANTS:
            out.append(f"- ほかに {len(mutants) - MAX_COMMENT_MUTANTS} 件")
    if reason:
        out += ["", f"ミューテーションテスト: {reason}"]
    if run_id := os.environ.get("GITHUB_RUN_ID"):
        url = f"{os.environ['GITHUB_SERVER_URL']}/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{run_id}"
        out += ["", f"[詳細]({url})"]
    return "\n".join(out) + "\n"


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(__doc__.strip().split("\n")[2], file=sys.stderr)
        return 2
    mutants: list[Mutant] = []
    reason = ""
    if packages := changed_packages(sys.argv[1]):
        output, reason = run_gremlins(sys.argv[1], packages)
        print(output)
        mutants = parse(output)
    else:
        print("No changed Go files in the target packages.")
    if reason:
        print(f"::warning title=Mutation testing did not finish::{reason}")
    print(f"\n{len(mutants)} surviving mutant(s).")

    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write(summarize(mutants, reason))
    if len(sys.argv) == 3:
        with open(sys.argv[2], "w", encoding="utf-8") as file:
            file.write(comment(mutants, reason))
    return 0


if __name__ == "__main__":
    sys.exit(main())
