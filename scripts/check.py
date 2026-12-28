#!/usr/bin/env python3
"""リポジトリの決まりの検査 (scripts/checks/) をまとめて流す (#2979、docs/testing.md)。

scripts/checks/ のモジュールを自動で見つけて順に流す。1 つが落ちても残りを流し、最後に、落ちた決まりをまとめて出す。
検査を足すときは、scripts/checks/ にファイルを 1 つ置けばよく、このファイルと ci.yml は変えない。

終了コードは、決まりに合わない箇所か、途中で失敗した検査があれば 1、引数の誤りなら 2 にする。
要る入力 (比較の元のコミット、PR の本文) がない検査は飛ばし、飛ばしたことを結果に出す。
"""

import argparse
import enum
import importlib
import os
import pkgutil
import subprocess
import sys
import traceback
from collections.abc import Mapping, Sequence
from dataclasses import dataclass
from pathlib import Path

import checks
from checklib import Check, Context, Finding, Input, Result
from checklib.github import annotation, code

ROOT = Path(__file__).resolve().parent.parent


class Status(enum.Enum):
    PASSED = "passed"
    REPORTED = "reported"
    SKIPPED = "skipped"
    FAILED = "failed"
    ERRORED = "errored"


@dataclass(frozen=True)
class Outcome:
    name: str
    check: Check
    status: Status
    findings: Sequence[Finding] = ()
    summary: str = ""
    comment: str = ""
    # 飛ばした理由か、途中で失敗したときのエラー
    detail: str = ""


def discover() -> dict[str, Check]:
    """scripts/checks/ の検査を、名前の順に返す。名前は、ファイル名の _ を - に替えたもの。"""
    found = {}
    for module in pkgutil.iter_modules(checks.__path__):
        if module.name.startswith("test_"):
            continue
        check = getattr(importlib.import_module(f"checks.{module.name}"), "CHECK", None)
        # 置いたのに流れない検査に気づけるよう、CHECK がなければ止める
        if not isinstance(check, Check):
            raise TypeError(f"scripts/checks/{module.name}.py must define CHECK")
        found[module.name.replace("_", "-")] = check
    return dict(sorted(found.items()))


def run_check(name: str, check: Check, context: Context) -> Outcome:
    """1 つの検査を流す。検査が例外で止まっても、残りの検査を流せるよう、結果にして返す。"""
    if missing := [need.value for need in check.needs if not context.has(need)]:
        return Outcome(name, check, Status.SKIPPED, detail=f"needs {', '.join(sorted(missing))}")
    try:
        result = check.run(context)
        if not isinstance(result, Result):
            result = Result(findings=result)
        # 途中で例外を出すジェネレーターもあるので、ここで最後まで読む
        findings = tuple(result.findings)
    except Exception:
        return Outcome(name, check, Status.ERRORED, detail=traceback.format_exc())
    if not findings:
        status = Status.PASSED
    else:
        status = Status.REPORTED if check.report_only else Status.FAILED
    return Outcome(name, check, status, findings, result.summary, result.comment)


def print_outcome(outcome: Outcome) -> None:
    level = "warning" if outcome.check.report_only else "error"
    print(f"== {outcome.name}: {outcome.check.title}")
    for finding in outcome.findings:
        if finding.annotate:
            print(annotation(level, finding.message, title=outcome.name, path=finding.path, line=finding.line))
        place = ":".join(filter(None, [finding.path, str(finding.line or "")]))
        print(": ".join(filter(None, [place, finding.text or finding.message])))
    if outcome.status is Status.ERRORED:
        print(annotation("error", "The check stopped with an error", title=outcome.name))
        print(outcome.detail.rstrip())
    if outcome.findings and outcome.check.docs:
        print(f"See {outcome.check.docs}.")
    note = f" ({outcome.detail})" if outcome.status is Status.SKIPPED else ""
    print(f"{outcome.status.value}{note}\n")


def summarize(outcomes: Sequence[Outcome]) -> str:
    """ジョブの要約に書く Markdown を返す。"""
    out = ["### Repository checks", "", "| Check | Rule | Result |", "| --- | --- | --- |"]
    for o in outcomes:
        count = f" ({len(o.findings)})" if o.findings else ""
        out.append(f"| {o.name} | {o.check.title} | {o.status.value}{count} |")
    out.append("")
    for o in outcomes:
        if o.summary:
            out += [o.summary.rstrip(), ""]
        elif o.findings:
            out += [f"#### {o.name}", ""]
            for f in o.findings:
                place = ":".join(filter(None, [f.path, str(f.line or "")]))
                out.append(f"- {code(place)}: {f.message}" if place else f"- {f.message}")
            out.append("")
    return "\n".join(out) + "\n"


def write_comments(directory: Path, outcomes: Sequence[Outcome]) -> None:
    """PR にコメントを書く検査の本文を、<検査の名前>.md に書く。

    1 行目の HTML のコメントは、次の実行で同じコメントを探すのに使う (scripts/update-pr-comment.sh)。
    書くことがなければ空のファイルにし、前のコメントを消させる。流せなかった検査のファイルは作らず、前のコメントを残す。
    """
    directory.mkdir(parents=True, exist_ok=True)
    for o in outcomes:
        if o.check.comments and o.status not in (Status.SKIPPED, Status.ERRORED):
            body = f"<!-- {o.name} -->\n{o.comment}" if o.comment else ""
            (directory / f"{o.name}.md").write_text(body, encoding="utf-8")


def merge_base(root: Path, ref: str) -> str:
    """ref と HEAD が分かれたコミットを返す。ref が先に進んでいても、その変更を HEAD が消したものと数えないようにする。"""
    return subprocess.run(
        ["git", "-C", str(root), "merge-base", ref, "HEAD"], check=True, capture_output=True, text=True,
    ).stdout.strip()


def main(argv: Sequence[str], available: Mapping[str, Check], root: Path = ROOT) -> int:
    parser = argparse.ArgumentParser(description="Run the repository checks in scripts/checks/.")
    parser.add_argument("names", nargs="*", metavar="check", help="checks to run (default: all)")
    parser.add_argument("--list", action="store_true", help="list the checks and exit")
    base = parser.add_mutually_exclusive_group()
    base.add_argument("--base", default="origin/main", help="commit to compare HEAD with (default: %(default)s)")
    base.add_argument("--no-base", action="store_true", help="skip the checks that need a diff")
    parser.add_argument("--pr-body", type=Path, metavar="FILE", help="file that contains the pull request body")
    parser.add_argument("--comment-dir", type=Path, metavar="DIR", help="write the pull request comments to DIR")
    args = parser.parse_args(argv)

    if args.list:
        for name, check in available.items():
            print(f"{name}: {check.title}{' (report only)' if check.report_only else ''}")
        return 0
    if unknown := sorted(set(args.names) - set(available)):
        parser.error(f"unknown check: {', '.join(unknown)} (available: {', '.join(available)})")
    selected = {name: check for name, check in available.items() if not args.names or name in args.names}

    context = Context(root)
    # 差分が要る検査を流さないなら、比較の元のコミットがなくても止めない
    if not args.no_base and any(Input.DIFF in check.needs for check in selected.values()):
        try:
            context.base = merge_base(root, args.base)
        except subprocess.CalledProcessError as e:
            parser.error(f"cannot compare HEAD with {args.base}: {e.stderr.strip() or 'no common ancestor'}")
    if args.pr_body:
        try:
            context.pr_body = args.pr_body.read_text(encoding="utf-8")
        except OSError as e:
            parser.error(f"cannot read the pull request body: {e}")

    outcomes = []
    for name, check in selected.items():
        outcomes.append(run_check(name, check, context))
        print_outcome(outcomes[-1])

    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write(summarize(outcomes))
    if args.comment_dir:
        write_comments(args.comment_dir, outcomes)

    counts = ", ".join(f"{sum(o.status is s for o in outcomes)} {s.value}" for s in Status)
    print(f"{len(outcomes)} check(s): {counts}")
    failed = [o for o in outcomes if o.status in (Status.FAILED, Status.ERRORED)]
    for o in failed:
        print(f"- {o.name}: {o.check.title}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:], discover()))
