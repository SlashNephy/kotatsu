#!/usr/bin/env python3
"""PR で足したテストと変えたテストを、負荷をかけて繰り返し流し、時々失敗するテストを見つける (#3457、docs/testing.md)。

使い方: scripts/repeat_changed_tests.py go|web [--base HEAD^1 | --all] [--runs 100] [--seconds 240] [--jobs CPU の数の 4 倍]

CPU の数の 4 倍のプロセスで同時に流し、負荷が高いときだけ失敗するテストを見つける。2 倍では、#3440 の不具合を見つけられなかった。
対象ごとに --runs 回流すか、--seconds 秒たつまで続ける。1 回でも失敗したら、終了コードを 1 にする。
時間が足りず 1 回も流せなかった対象は、流していないことを結果に出し、失敗にはしない。

Go は、変えた行を含むテストの関数だけを流す。関数の外 (補助の関数や変数) を変えたときは、そのファイルのテストをすべて流す。
テストのないファイルなら、同じパッケージのテストをすべて流す。
Vitest は、変えたテストのファイルを流す。
製品のコードだけを変えたために不安定になったテストと、テストでないファイルに置いた補助の変更は、対象にしない。
--all を渡すと、変えたかどうかによらず、すべてのテストを流す。毎日の実行 (.github/workflows/repeat-tests.yml) で使う。
"""

import argparse
import enum
import os
import re
import subprocess
import sys
import tempfile
import time
from collections import Counter
from collections.abc import Collection, Sequence
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass, field
from pathlib import Path, PurePosixPath

from checklib import GENERATED, Diff
from checklib.gitdiff import read_diff
from checklib.github import code

ROOT = Path(__file__).resolve().parent.parent
GO_FILE = re.compile(r"^backend/.*_test\.go$")
WEB_FILE = re.compile(r"^frontend/src/.*\.test\.tsx?$")
GO_TEST = re.compile(r"^func (Test\w*)\(")
GO_TEST_LINE = re.compile(GO_TEST.pattern, re.MULTILINE)
# import と同じく、変えてもほかのテストに影響しない行。ビルドの条件のコメントは除く
GO_IGNORED = re.compile(r"^\s*$|^//(?!go:build)")
# -race のプログラムは、終わる前に既定で 1 秒待つ。待つ間は CPU が空き、短いテストに負荷がかからないので、待たせない
GORACE = "atexit_sleep_ms=0"
# 失敗したテストの名前。Go は「--- FAIL: 名前 (秒)」、Vitest は「 FAIL  ファイル > 名前」の行に出す
FAILED_TEST = re.compile(r"^\s*--- FAIL: (\S+)|^ FAIL  \S+ > (.+)$", re.MULTILINE)
GO_IMPORT = re.compile(r"^import(?: \($| (?!\())")
# Vitest のテスト 1 件の上限と、結果を待つ関数 (findByRole など、frontend/src/test/setup.ts) の上限 (ミリ秒)。
# 既定の 5 秒では、待ち方に誤りのないテストも負荷で時間切れになる
WEB_TEST_TIMEOUT = 120_000
WEB_ASYNC_TIMEOUT = 30_000
# Node.js のプロセスごと異常終了したときの出力。テストの失敗ではないので、数だけを結果に出す
CRASHED = re.compile(r"Worker exited unexpectedly with signal")
WEB_FAILED = re.compile(r"Tests .*\d+ failed")
# 1 回にかけてよい時間 (秒)。止まったままのテストも、失敗として見つける
# DB を使うテストの多いパッケージは、負荷をかけると 1 回に 5 分を超えることがある
RUN_TIMEOUT = 900
# 1 回に流す Go のテストの関数の数の上限。DB を使うテストが数百件あるパッケージは、まとめて流すと負荷の下で RUN_TIMEOUT を超える
GO_TESTS_PER_RUN = 40
# CI の Vitest は、出力に色を付ける
COLOR = re.compile(r"\x1b\[[0-9;]*m")
# Go のテストが時間切れになったときの出力の始まり。止まっていたテストの名前が続き、その後ろにすべての goroutine の長い出力がある
GO_TIMED_OUT = "panic: test timed out"
# 対象ごとに出す、失敗したときの出力の数と行数
SHOWN_FAILURES = 2
SHOWN_LINES = 80


class Result(enum.Enum):
    PASSED = enum.auto()
    FAILED = enum.auto()
    CRASHED = enum.auto()


@dataclass
class Target:
    name: str
    command: Sequence[str]
    directory: Path
    runs: int = 0
    crashes: int = 0
    outputs: list[str] = field(default_factory=list)


def go_tests(text: str, lines: Collection[int]) -> list[str] | None:
    """text のテストの関数のうち、lines の行を含むものを返す。関数の外の行があれば、すべてを返す。

    関数の外を変えたのに、このファイルにテストがなければ None を返す。
    関数の外でも、import、空行、コメントは、ほかのテストに影響しないので数えない。
    """
    spans: list[tuple[str, int, int]] = []
    name, start = "", 0
    ignored: set[int] = set()
    importing = False
    for number, line in enumerate(text.splitlines(), 1):
        if GO_IGNORED.match(line):
            ignored.add(number)
        elif importing or GO_IMPORT.match(line):
            ignored.add(number)
            importing = line != ")" and (importing or line.endswith("("))
        if m := GO_TEST.match(line):
            name, start = m.group(1), number
        if name and (line == "}" or (number == start and line.endswith("}"))):
            spans.append((name, start, number))
            name = ""
    names = [n for n, _, _ in spans if n != "TestMain"]
    touched = {n for n, first, last in spans for line in lines if first <= line <= last}
    outside = any(not any(first <= line <= last for _, first, last in spans) for line in lines if line not in ignored)
    if outside or "TestMain" in touched:
        return names or None
    return [n for n in names if n in touched]


def package_tests(directory: Path) -> list[str]:
    """directory のテストの関数をすべて返す。"""
    return [
        name for path in sorted(directory.glob("*_test.go"))
        for name in GO_TEST_LINE.findall(path.read_text(encoding="utf-8")) if name != "TestMain"
    ]


def changed_lines(diff: Diff, path: str) -> set[int]:
    """path の変えた行の番号を、変えた後のファイルで数えて返す。行を消しただけの箇所は、関数を特定できないので 0 にする。"""
    lines: set[int] = set()
    for hunk in diff.hunks.get(path, []):
        lines |= {number for number, _ in hunk.added} or {0}
    return lines


def go_selection(root: Path, diff: Diff) -> dict[str, list[str]]:
    """流すテストの関数を、backend/ から見たパッケージのフォルダごとに返す。"""
    selected: dict[str, set[str]] = {}
    for path in sorted(diff.hunks):
        if not GO_FILE.search(path) or GENERATED.search(path) or not (root / path).exists():
            continue
        names = go_tests((root / path).read_text(encoding="utf-8"), changed_lines(diff, path))
        if names is None:
            names = package_tests((root / path).parent)
        if names:
            selected.setdefault(str(PurePosixPath(path).parent.relative_to("backend")), set()).update(names)
    return {package: sorted(names) for package, names in selected.items()}


def web_selection(root: Path, diff: Diff) -> list[str]:
    """流す Vitest のファイルを、frontend/ から見たパスで返す。"""
    return [
        path.removeprefix("frontend/") for path in sorted(diff.hunks)
        if WEB_FILE.search(path) and not GENERATED.search(path) and (root / path).exists()
    ]


def all_go_tests(root: Path) -> dict[str, list[str]]:
    """backend/ のすべてのテストの関数を、パッケージのフォルダごとに返す。"""
    directories = sorted({path.parent for path in (root / "backend").rglob("*_test.go")})
    tests = {d.relative_to(root / "backend").as_posix(): package_tests(d) for d in directories}
    return {package: names for package, names in tests.items() if names}


def all_web_tests(root: Path) -> list[str]:
    """すべての Vitest のファイルを返す。"""
    files = (root / "frontend/src").rglob("*.test.ts*")
    return sorted(path for path in (f.relative_to(root / "frontend").as_posix() for f in files) if WEB_FILE.search(f"frontend/{path}"))


def split(names: Sequence[str]) -> list[Sequence[str]]:
    """テストの名前を、GO_TESTS_PER_RUN 件までの組に分ける。遅いテストは同じファイルに並ぶことが多いので、1 件ずつ順に別の組へ入れる。"""
    count = -(-len(names) // GO_TESTS_PER_RUN)
    return [names[i::count] for i in range(count)]


def go_targets(root: Path, selection: dict[str, list[str]], binaries: Path) -> list[Target]:
    targets = []
    for index, (package, names) in enumerate(selection.items()):
        binary = binaries / f"{index}.test"
        subprocess.run(["go", "test", "-c", "-race", "-o", str(binary), f"./{package}"], check=True, cwd=root / "backend")
        # ほかの OS だけでビルドするテストしかなければ、バイナリはできない
        if not binary.exists():
            print(f"{package}: no tests on this OS")
            continue
        # 多くの入力を流す重いテストは、-test.short で入力を減らす。繰り返しでは、時々失敗するかどうかだけを見る
        parts = split(names)
        for number, part in enumerate(parts, 1):
            command = [str(binary), f"-test.run=^({'|'.join(part)})$", "-test.short", f"-test.timeout={RUN_TIMEOUT}s"]
            name = package if len(parts) == 1 else f"{package} ({number}/{len(parts)})"
            targets.append(Target(name, command, root / "backend" / package))
    return targets


def web_targets(root: Path, selection: Sequence[str]) -> list[Target]:
    return [
        Target(path, ["pnpm", "exec", "vp", "test", "run", f"--testTimeout={WEB_TEST_TIMEOUT}", path], root / "frontend")
        for path in selection
    ]


def decode(output: bytes) -> str:
    return COLOR.sub("", output.decode("utf-8", errors="replace"))


def excerpt(output: str) -> str:
    """失敗した原因の分かる部分だけを返す。"""
    if (start := output.find(GO_TIMED_OUT)) >= 0:
        return "\n".join(output[start:].splitlines()[:SHOWN_LINES])
    return "\n".join(output.splitlines()[-SHOWN_LINES:])


def run_once(target: Target, deadline: float) -> tuple[Result, str] | None:
    """target を 1 回流し、結果と出力を返す。時間が足りなければ、流さずに None を返す。"""
    if time.monotonic() >= deadline:
        return None
    try:
        done = subprocess.run(
            target.command, cwd=target.directory, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            stdin=subprocess.DEVNULL, timeout=RUN_TIMEOUT + 30, env={**os.environ, "GORACE": GORACE, "VITE_TEST_ASYNC_TIMEOUT": str(WEB_ASYNC_TIMEOUT)},
        )
    except subprocess.TimeoutExpired as error:
        output = decode(error.stdout or b"")
        return Result.FAILED, f"{output}\nThe test did not finish in time"
    output = decode(done.stdout)
    if done.returncode == 0:
        return Result.PASSED, output
    crashed = CRASHED.search(output) and not WEB_FAILED.search(output)
    return Result.CRASHED if crashed else Result.FAILED, output


def repeat(targets: Sequence[Target], runs: int, seconds: float, jobs: int) -> None:
    """targets を 1 回ずつ順に、runs 回まで流す。時間が足りないときも、どの対象も同じくらいの回数になる。"""
    deadline = time.monotonic() + seconds
    with ThreadPoolExecutor(jobs) as pool:
        futures = [(target, pool.submit(run_once, target, deadline)) for _ in range(runs) for target in targets]
        for target, future in futures:
            if (done := future.result()) is None:
                continue
            result, output = done
            target.runs += 1
            target.crashes += result is Result.CRASHED
            if result is Result.FAILED:
                target.outputs.append(output)


def failed_tests(output: str) -> set[str]:
    """1 回の出力から、失敗したテストの名前を返す。"""
    return {go or web for go, web in FAILED_TEST.findall(output)}


def report(targets: Sequence[Target]) -> str:
    """結果を Markdown のテーブルで返す。"""
    out = ["### Repeated tests", "", "| Target | Runs | Failures | Crashes | Failed tests |", "| --- | ---: | ---: | ---: | --- |"]
    for target in targets:
        names = Counter(name for output in target.outputs for name in failed_tests(output))
        failed = "<br>".join(f"{code(name)} ({count})" for name, count in names.most_common()).replace("|", "\\|")
        out.append(f"| {target.name} | {target.runs or 'not run'} | {len(target.outputs)} | {target.crashes} | {failed} |")
    return "\n".join(out) + "\n"


def main(argv: Sequence[str], root: Path = ROOT) -> int:
    parser = argparse.ArgumentParser(description="Repeat the changed tests under load.")
    parser.add_argument("kind", choices=("go", "web"))
    scope = parser.add_mutually_exclusive_group()
    scope.add_argument("--base", default="HEAD^1", help="commit to compare with (default: %(default)s)")
    scope.add_argument("--all", action="store_true", help="repeat every test, not only the changed ones")
    parser.add_argument("--runs", type=int, default=100, help="runs of each target (default: %(default)s)")
    parser.add_argument("--seconds", type=float, default=240, help="time limit of all the runs (default: %(default)s)")
    parser.add_argument("--jobs", type=int, default=4 * (os.cpu_count() or 1), help="parallel runs (default: four times the CPUs)")
    args = parser.parse_args(argv)

    diff = None if args.all else read_diff(root, args.base)
    with tempfile.TemporaryDirectory() as binaries:
        if args.kind == "go":
            targets = go_targets(root, go_selection(root, diff) if diff is not None else all_go_tests(root), Path(binaries))
        else:
            targets = web_targets(root, web_selection(root, diff) if diff is not None else all_web_tests(root))
        if not targets:
            print("No changed tests")
            return 0
        repeat(targets, args.runs, args.seconds, args.jobs)

    for target in targets:
        for output in target.outputs[:SHOWN_FAILURES]:
            print(f"== {target.name}", excerpt(output), sep="\n")
    table = report(targets)
    print(table)
    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as f:
            f.write(table)
    # どの回も異常終了したら、偶然の異常終了ではない
    return 1 if any(target.outputs or 0 < target.runs == target.crashes for target in targets) else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
