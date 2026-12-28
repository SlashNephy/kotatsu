"""設計書 (docs/spec.v1.md) への参照が実在する章を指しているかを確認する (#2971、docs/writing.md)。

git が管理するファイルと、まだ追跡していないファイル (.gitignore の対象を除く) のすべてを見る。
章を消すと、変更していない行の参照も切れるため、差分だけでなく全体を見る。確認するのは次の 3 つ。

- 章の番号での参照 (「設計書」か spec.v1.md の後に番号を続けたもの) が実在する章を指すこと。書き方が docs/writing.md の形であること
- 設計書の中のリンク (#アンカー) が実在する見出しを指すこと
- ほかの文書から設計書へのリンク (spec.v1.md の後に #アンカーを続けたもの) が実在する見出しを指すこと

番号とアンカーの組み合わせは見ない。章を入れ替えて番号がずれても、ずれた先の章が実在すれば気づけない。
"""

import re
import unicodedata
from collections import Counter
from collections.abc import Iterator
from urllib.parse import unquote

from checklib import Check, Context, Finding

SPEC = "docs/spec.v1.md"

HEADING = re.compile(r"#{1,6} +(.+?)(?: +#+)? *$")
# 見出しの先頭の番号。章は「5. 」、セクションは「5.5 」、付録は「付録 A. 」で始まる
HEADING_NUMBER = re.compile(r"(\d+\.\d+) |(\d+)\. |(付録 [A-Z])\. ")

# 章の番号での参照と読めるもの。書き方の揺れも拾えるよう、間の空白、「の」、括弧、リンクの記法を許す
LOOSE = re.compile(
    r"設計書(?:`|\]\([^)]*\))?[\s「（(の第]{0,3}(?=\d+\.\d|\d+\s*[章)）、]|付録\s*[A-ZＡ-Ｚ])"
    r"|spec\.v1\.md[`)]*[\s「（(の第]{1,3}(?=\d+\.\d|\d+\s*章|付録\s*[A-ZＡ-Ｚ])"
)
PREFIXES = ("設計書 ", "spec.v1.md ")
NUMBER = re.compile(r"(\d+\.\d+)(?!\.?\d)|(\d+) 章|(付録 [A-Z])(?![A-Za-z])")
# 「、」で並べた続き。Issue の番号は読み飛ばす
ISSUE = re.compile(r"、#\d+")
# 並べた続きのうち、NUMBER の形でないもの
LOOSE_NEXT = re.compile(r"、\s*(?:\d+\.\d|\d+\s*[章)）、]|付録\s*[A-ZＡ-Ｚ])")

LINK_IN_SPEC = re.compile(r"\]\(#([^)\s]*)\)")
LINK_TO_SPEC = re.compile(r"spec\.v1\.md#([^)\s\"'`<>、。]*)")


def number_of(m: re.Match[str]) -> str:
    """HEADING_NUMBER と NUMBER の一致から、「5.5」「5」「付録 A」の形の番号を返す。"""
    return m.group(1) or m.group(2) or m.group(3)


def slug(heading: str) -> str:
    """見出しの文から、GitHub と同じ決まりでアンカーを作る。文字、結合文字、数字、接続の記号、空白、「-」だけを残す。"""
    text = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", heading).lower()
    kept = (c for c in text if c in " -" or unicodedata.category(c)[0] in "LM" or unicodedata.category(c) in ("Nd", "Pc"))
    return "".join(kept).replace(" ", "-")


def parse_spec(text: str) -> tuple[set[str], set[str]]:
    """設計書の見出しから、章の番号とアンカーの一覧を作る。"""
    numbers: set[str] = set()
    anchors: set[str] = set()
    seen: Counter[str] = Counter()
    in_fence = False
    for line in text.split("\n"):
        if line.lstrip().startswith("```"):
            in_fence = not in_fence
        m = None if in_fence else HEADING.match(line)
        if m is None:
            continue
        heading = m.group(1)
        if number := HEADING_NUMBER.match(heading):
            numbers.add(number_of(number))
        # 同じ見出しの 2 つ目からは、-1、-2 と番号が付く
        base = slug(heading)
        anchors.add(f"{base}-{seen[base]}" if seen[base] else base)
        seen[base] += 1
    return numbers, anchors


def check_numbers(line: str, numbers: set[str]) -> Iterator[str]:
    """1 行の中の、章の番号での参照を確認する。"""
    for loose in LOOSE.finditer(line):
        pos = loose.end()
        m = NUMBER.match(line, pos)
        if loose.group() not in PREFIXES or m is None:
            yield f'write the reference as described in docs/writing.md: "{line[loose.start():pos + 6]}"'
            continue
        while m is not None:
            if number_of(m) not in numbers:
                yield f'section "{m.group()}" does not exist in {SPEC}'
            pos = m.end()
            while issue := ISSUE.match(line, pos):
                pos = issue.end()
            m = NUMBER.match(line, pos + 1) if line.startswith("、", pos) else None
        if LOOSE_NEXT.match(line, pos):
            yield f'write the reference as described in docs/writing.md: "{line[loose.start():pos + 6]}"'


def check_line(path: str, line: str, numbers: set[str], anchors: set[str]) -> Iterator[str]:
    yield from check_numbers(line, numbers)
    links = LINK_TO_SPEC.findall(line)
    if path == SPEC:
        links += LINK_IN_SPEC.findall(line)
    for anchor in links:
        if unquote(anchor) not in anchors:
            yield f'anchor "#{anchor}" does not exist in {SPEC}'


def run(context: Context) -> Iterator[Finding]:
    numbers, anchors = parse_spec(context.read(SPEC) or "")
    if not numbers:
        yield Finding("no numbered sections found", SPEC)
        return
    for path in context.files:
        text = context.read(path)
        if text is None or not ("設計書" in text or "spec.v1.md" in text):
            continue
        for i, line in enumerate(text.split("\n"), 1):
            for message in check_line(path, line, numbers, anchors):
                yield Finding(message, path, i, line.strip()[:200])


CHECK = Check(f"References to {SPEC} point to existing sections", run, docs="docs/writing.md")
