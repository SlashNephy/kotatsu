"""固定の時間を待つコードを、テストに新しく足していないかを確認する (#3457、docs/testing.md)。

待つ時間が必要なテストもあるので、警告だけを出す。0 ミリ秒の setTimeout は、次のタスクまで待つだけなので見ない。
変数に入れた時間は、0 かどうかを見分けられないので警告する。同じ行のまま移したものは、新しく足したものと数えない。
"""

import re
from collections import Counter
from collections.abc import Iterator

from checklib import GENERATED, Check, Context, Finding, Input

GO = re.compile(r"^backend/.*_test\.go$")
SCRIPT = re.compile(r"^frontend/(?:.*\.(?:test|spec)\.[cm]?[jt]sx?|e2e/.*\.[cm]?[jt]sx?)$")
GO_WAIT = re.compile(r"\btime\.Sleep\(")
# 待つために使う setTimeout は、Promise の resolve をそのまま渡す。ほかの使い方 (偽物の時計や中断) には当てない
SCRIPT_WAIT = re.compile(r"\bwaitForTimeout\(|\bsetTimeout\(\s*(?:resolve|done|r)\s*,(?!\s*0\s*\))")
COMMENT = re.compile(r"^\s*(?://|/?\*)|\s//")


def waits(pattern: re.Pattern[str], lines: list[tuple[int, str]]) -> Iterator[tuple[int, str]]:
    """固定の時間を待つ行を、行の番号と内容の組で返す。"""
    for number, text in lines:
        comment = COMMENT.search(text)
        if pattern.search(text, 0, comment.start() if comment else len(text)):
            yield number, text.strip()


def run(context: Context) -> Iterator[Finding]:
    added: list[tuple[str, int, str]] = []
    moved: Counter[str] = Counter()
    for path, hunks in sorted(context.diff.hunks.items()):
        pattern = GO_WAIT if GO.search(path) else SCRIPT_WAIT if SCRIPT.search(path) else None
        if pattern is None or GENERATED.search(path):
            continue
        for hunk in hunks:
            moved.update(text for _, text in waits(pattern, hunk.removed))
            added += [(path, number, text) for number, text in waits(pattern, hunk.added)]
    for path, number, text in added:
        if moved[text] > 0:
            moved[text] -= 1
            continue
        yield Finding("Wait for the result itself instead of a fixed time", path, number, text)


CHECK = Check(
    "No new test waits for a fixed time", run, needs=frozenset({Input.DIFF}), report_only=True, docs="docs/testing.md",
)
