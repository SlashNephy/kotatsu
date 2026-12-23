"""useMemo と useCallback を新しく書いていないかを確認する (#2979、AGENTS.md)。

React Compiler がメモ化するので、手で書かない (#1684)。今あるものは残すので、足した行と書き換えた行だけを見る。
今ある呼び出しを同じ変更箇所で書き換えたものと、同じ行のままほかの場所に移したものは、新しく書いたものと数えない。
"""

import re
from collections import Counter
from collections.abc import Iterator

from checklib import GENERATED, Check, Context, Finding, Input

SOURCE = re.compile(r"^frontend/.*\.[cm]?[jt]sx?$")
# 型引数の途中で改行した呼び出しも見つける。import とコメントの中の名前には当てない
CALL = re.compile(r"\b(useMemo|useCallback)\s*[<(]")
COMMENT = re.compile(r"^\s*\{?(?://|/?\*)|\s//")


def calls(lines: list[tuple[int, str]]) -> Iterator[tuple[str, int, str]]:
    """行の中の呼び出しを、関数の名前、行の番号、行の内容の組で返す。"""
    for number, text in lines:
        comment = COMMENT.search(text)
        for m in CALL.finditer(text, 0, comment.start() if comment else len(text)):
            yield m.group(1), number, text.strip()


def run(context: Context) -> Iterator[Finding]:
    added: list[tuple[str, str, int, str]] = []
    moved: Counter[str] = Counter()
    for path, hunks in sorted(context.diff.hunks.items()):
        if not SOURCE.search(path) or GENERATED.search(path):
            continue
        for hunk in hunks:
            removed = list(calls(hunk.removed))
            for name, number, text in calls(hunk.added):
                rewritten = next((call for call in removed if call[0] == name), None)
                if rewritten:
                    removed.remove(rewritten)
                else:
                    added.append((name, path, number, text))
            moved.update(text for _, _, text in removed)
    for name, path, number, text in added:
        if moved[text] > 0:
            moved[text] -= 1
            continue
        yield Finding(f"Write the value or function without {name}; React Compiler memoizes it", path, number, text)


CHECK = Check("No new useMemo or useCallback is written by hand", run, needs=frozenset({Input.DIFF}), docs="AGENTS.md")
