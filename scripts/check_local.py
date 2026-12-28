#!/usr/bin/env python3
"""手元で、変えたファイルに関わる検査をまとめて流す (#3104、docs/testing.md)。

リポジトリの決まり (scripts/check.py)、生成物、lint、型、テスト、ビルドを確認する。
origin/main から分かれた後の変更 (コミットしていないものも含む) を見て、関わる検査だけを流す。振り分けは、CI と同じ scripts/ci-changes.sh に任せる。
1 つが落ちても残りを流し、最後に、落ちた検査をまとめて出す。

E2E、Storybook、スクリーンショット、wasm、イメージ、ほかの OS のテストは流さない。CI に任せる。
"""

import argparse
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
from collections.abc import Callable, Collection, Iterable, Sequence
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from pathlib import Path, PurePosixPath

ROOT = Path(__file__).resolve().parent.parent
PROJECTS = ("rules", "backend", "frontend")
ALL_PACKAGES = ["./..."]


@dataclass(frozen=True)
class GoPackage:
    # リポジトリのルートから見たフォルダ
    directory: str
    import_path: str
    # 直接と間接に import するパッケージ。テストだけの import は含まない
    deps: frozenset[str]
    test_imports: frozenset[str]
    # 埋め込むファイル。リポジトリのルートから見たパスで持つ
    embeds: frozenset[str]


@dataclass(frozen=True)
class Step:
    name: str
    command: Sequence[str]
    # 成功しても出力を出すか
    verbose: bool = False


def git(root: Path, *args: str, env: dict[str, str] | None = None) -> str:
    return subprocess.run(
        ["git", "-C", str(root), "-c", "core.quotePath=false", *args],
        check=True, capture_output=True, text=True, env=env,
    ).stdout


def changed_files(root: Path, base: str) -> list[str]:
    """base と HEAD が分かれた後に変えたファイルを返す。コミットしていない変更と、git に足していないファイルも含む。"""
    fork = git(root, "merge-base", base, "HEAD").strip()
    # 名前を変えたファイルは、元のパスに関わる検査も流せるよう、消したファイルと足したファイルに分ける
    tracked = git(root, "diff", "--name-only", "--no-renames", "-z", fork)
    untracked = git(root, "ls-files", "--others", "--exclude-standard", "-z")
    return sorted({path for path in (tracked + untracked).split("\0") if path})


def ci_jobs(root: Path, files: Iterable[str] | None) -> set[str]:
    """files に関わる CI のジョブを返す。None なら、すべてのジョブを返す。"""
    command = [str(root / "scripts/ci-changes.sh")] + (["--all"] if files is None else [])
    output = subprocess.run(
        command, check=True, stdout=subprocess.PIPE, text=True, input="".join(f"{f}\n" for f in files or ()),
    ).stdout
    return {name for name, _, value in (line.partition("=") for line in output.splitlines()) if value == "true"}


def go_packages(root: Path) -> list[GoPackage]:
    fields = "ImportPath,Dir,Deps,TestImports,XTestImports,EmbedFiles,TestEmbedFiles,XTestEmbedFiles"
    output = subprocess.run(
        ["mise", "-C", str(root / "backend"), "exec", "--", "go", "list", "-e", f"-json={fields}", "./..."],
        check=True, stdout=subprocess.PIPE, text=True,
    ).stdout
    decoder = json.JSONDecoder()
    packages = []
    rest = output.strip()
    while rest:
        p, end = decoder.raw_decode(rest)
        rest = rest[end:].lstrip()
        directory = Path(p["Dir"]).resolve().relative_to(root.resolve()).as_posix()
        embeds = [f for key in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles") for f in p.get(key, [])]
        packages.append(GoPackage(
            directory, p["ImportPath"], frozenset(p.get("Deps", [])),
            frozenset([*p.get("TestImports", []), *p.get("XTestImports", [])]),
            frozenset(f"{directory}/{f}" for f in embeds),
        ))
    return packages


def select_packages(
    files: Iterable[str], packages: Collection[GoPackage], affects_go: Callable[[list[str]], bool],
) -> list[str]:
    """files を変えたときにテストするパッケージを返す。変えたパッケージと、それに依存するパッケージを選ぶ。

    どのパッケージに関わるか分からないファイル (testdata、go.mod など) は、affects_go が真なら、すべてのパッケージを選ぶ。
    """
    by_directory = {p.directory: p.import_path for p in packages}
    embedded = {f: p.import_path for p in packages for f in p.embeds}
    changed, tested, unknown = set(), set(), []
    for file in files:
        directory = PurePosixPath(file).parent.as_posix()
        if file.startswith("frontend/"):
            # Go のテストは画面のファイルを読まない。画面のクエリは、生成した対応表 (backend/internal/web/graph/persisted) から読む
            continue
        if file in embedded:
            changed.add(embedded[file])
        elif file.startswith("backend/db/queries/") or file.endswith(".graphqls"):
            # 生成の元のファイル。生成した Go のファイルも変わるので、そちらから選ぶ
            continue
        elif file.endswith(".go") and directory in by_directory:
            # テストのファイルは、ほかのパッケージから import できない
            (tested if file.endswith("_test.go") else changed).add(by_directory[directory])
        else:
            unknown.append(file)
    if unknown and affects_go(unknown):
        return ALL_PACKAGES
    changed |= {p.import_path for p in packages if p.deps & changed}
    return sorted(tested | changed | {p.import_path for p in packages if p.test_imports & changed})


def packages_to_test(root: Path, files: Collection[str] | None) -> list[str]:
    if files is None:
        return ALL_PACKAGES
    try:
        packages = go_packages(root)
    except subprocess.CalledProcessError:
        # go.mod の誤りなど。残りの検査を流せるよう止めずに、go test に同じ誤りを出させる
        return ALL_PACKAGES
    return select_packages(files, packages, lambda unknown: "go" in ci_jobs(root, unknown))


def snapshot(root: Path) -> str:
    """作業ツリーの今の内容 (コミットしていない変更を含む) を、git の tree にして返す。手元の index は変えない。"""
    with tempfile.TemporaryDirectory() as directory:
        env = os.environ | {"GIT_INDEX_FILE": str(Path(directory) / "index")}
        git(root, "read-tree", "HEAD", env=env)
        git(root, "add", "-A", env=env)
        return git(root, "write-tree", env=env).strip()


class Runner:
    def __init__(self, root: Path) -> None:
        self.root = root
        self.passed: list[str] = []
        self.failed: list[str] = []
        self._lock = threading.Lock()

    def run(self, step: Step) -> bool:
        started = time.monotonic()
        # 並行に流しても混ざらないよう、出力は終わってからまとめて出す
        result = subprocess.run(
            step.command, cwd=self.root, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            encoding="utf-8", errors="replace", check=False,
        )
        ok = result.returncode == 0
        self.report(step.name, ok, result.stdout if step.verbose or not ok else "", time.monotonic() - started)
        return ok

    def report(self, name: str, ok: bool, output: str, seconds: float) -> None:
        with self._lock:
            if output:
                print(f"== {name}\n{output.rstrip()}")
            print(f"{'passed' if ok else 'FAILED'}: {name} ({seconds:.0f}s)", flush=True)
            (self.passed if ok else self.failed).append(name)

    def generate(self, name: str, commands: Sequence[Step]) -> None:
        """生成物を作り直し、作業ツリーの内容が変わらないことを確認する。"""
        before = snapshot(self.root)
        started = time.monotonic()
        if not all([self.run(step) for step in commands]):
            return
        after = snapshot(self.root)
        files = git(self.root, "diff", "--name-status", before, after)
        note = f"The generated files were out of date. They have been regenerated; review and commit them.\n{files}"
        self.report(name, not files, note if files else "", time.monotonic() - started)


def in_project(root: Path, project: str, *command: str) -> list[str]:
    """プロジェクトのツールで、そのフォルダの中でコマンドを流す。"""
    return ["mise", "-C", str(root / project), "exec", "--", *command]


def main(argv: Sequence[str], root: Path = ROOT) -> int:
    parser = argparse.ArgumentParser(description="Run the checks that are related to the changed files.")
    parser.add_argument("projects", nargs="*", metavar="project", help=f"projects to check: {', '.join(PROJECTS)} (default: all)")
    parser.add_argument("--all", action="store_true", help="run every check, including the tests of all the Go packages")
    parser.add_argument("--base", default="origin/main", help="commit to compare with (default: %(default)s)")
    parser.add_argument("--jobs", type=int, default=2, metavar="N", help="checks to run in parallel (default: %(default)s)")
    args = parser.parse_args(argv)
    if unknown := sorted(set(args.projects) - set(PROJECTS)):
        parser.error(f"unknown project: {', '.join(unknown)} (available: {', '.join(PROJECTS)})")
    if args.jobs < 1:
        parser.error("--jobs must be 1 or more")
    projects = args.projects or PROJECTS

    def related() -> tuple[list[str] | None, set[str]]:
        files = None if args.all else changed_files(root, args.base)
        jobs = ci_jobs(root, files)
        return files, {
            name for name, project in (("go", "backend"), ("generate", "backend"), ("web", "frontend"))
            if name in jobs and project in projects
        }

    try:
        files, jobs = related()
    except subprocess.CalledProcessError as e:
        parser.error(f"cannot compare with {args.base}: {(e.stderr or '').strip() or 'no common ancestor'}")

    runner = Runner(root)
    if "rules" in projects:
        runner.run(Step("rules", [sys.executable, "scripts/check.py", "--base", args.base], verbose=True))

    with tempfile.TemporaryDirectory() as dist:
        # 生成は同じファイルを書き、後の検査が生成物を読むので、並行に流さない。Go の生成が作るスキーマを、画面の生成が読む。
        # 作り直した生成物に関わる検査も流せるよう、変えたファイルを読み直す
        if "generate" in jobs:
            runner.generate("backend: generated files", [Step("backend: generate", ["mise", "run", "//backend:generate"])])
            files, jobs = related()
        if "web" in jobs:
            runner.generate("frontend: generated files", [
                Step("frontend: relay", ["mise", "run", "//frontend:relay"]),
                # ルーティングの定義 (routeTree.gen.ts) は、ビルドが作り直す。
                # 既定の出力先は Go のバイナリに埋め込むフォルダなので、置き換えないよう、別のフォルダに出す
                Step("frontend: build", in_project(root, "frontend", "pnpm", "exec", "vp", "build", "--outDir", f"{dist}/app")),
            ])
            files, jobs = related()

        steps = []
        if "go" in jobs:
            packages = packages_to_test(root, files)
            steps += [
                Step("backend: lint", ["mise", "run", "//backend:lint"]),
                Step("backend: format", in_project(root, "backend", "golangci-lint", "fmt", "--diff")),
                Step("backend: go mod tidy", in_project(root, "backend", "go", "mod", "tidy", "-diff")),
            ]
            if packages:
                print(f"backend: test runs {'all the packages' if packages == ALL_PACKAGES else f'{len(packages)} package(s)'}")
                steps.append(Step("backend: test", ["mise", "run", "//backend:test:db", *packages]))
        if "web" in jobs:
            steps += [
                # 生成は済んでいるので、依存するタスクを流さない。同時に流すと、生成物を消して作り直す間に、ほかの検査が読む
                Step("frontend: lint", ["mise", "run", "--skip-deps", "//frontend:lint"]),
                Step("frontend: test", in_project(root, "frontend", "pnpm", "exec", "vp", "test", "run", "--testTimeout=20000")),
                Step("frontend: demo", in_project(
                    root, "frontend", "pnpm", "exec", "vp", "build", "--mode", "demo", "--outDir", f"{dist}/demo")),
            ]
        with ThreadPoolExecutor(max_workers=args.jobs) as pool:
            list(pool.map(runner.run, steps))

    print(f"\n{len(runner.passed)} passed, {len(runner.failed)} failed")
    for name in runner.failed:
        print(f"- {name}")
    return 1 if runner.failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
