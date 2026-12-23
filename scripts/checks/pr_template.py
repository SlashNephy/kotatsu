"""PR の本文が、テンプレート (.github/pull_request_template.md) に従っているかを確認する (#2979)。

テンプレートの見出しとチェックリストの項目があり、チェックリストのほかの見出しの下に内容があることを見る。
見出しと項目を足すのは構わない。チェックを付けていない項目は、済んでいないことを示すので、落とさない。
"""

import re
from collections.abc import Iterator

from checklib import Check, Context, Finding, Input

TEMPLATE = ".github/pull_request_template.md"
# コードの囲みの始まり。後ろにバッククォートがあれば、囲みではなく行の中のコード
FENCE = re.compile(r"^ {0,3}(`{3,}(?=[^`]*$)|~{3,})")
# 行の中のコードか、HTML のコメントの始まり
CODE_OR_COMMENT = re.compile(r"(?<!`)(`+)(?!`).*?(?<!`)\1(?!`)|<!--")
HEADING = re.compile(r"^## +(.+?) *$")
ITEM = re.compile(r"^\s*[-*] \[[ xX]\] +(.+?)\s*$")


def visible_lines(text: str) -> Iterator[tuple[str, bool]]:
    """HTML のコメントを除いた行と、その行がコードの囲みの中かを返す。コードの中の <!-- はコメントとみなさない。"""
    fence = ""
    in_comment = False
    for line in text.replace("\r\n", "\n").split("\n"):
        if fence:
            # 囲みの終わりは、始まりと同じ記号を同じ数以上並べただけの行
            if re.fullmatch(rf" {{0,3}}{fence[0]}{{{len(fence)},}}[ \t]*", line):
                fence = ""
            yield line, True
            continue
        if not in_comment and (m := FENCE.match(line)):
            fence = m.group(1)
            yield line, True
            continue
        shown = ""
        while line:
            if in_comment:
                _, end, line = line.partition("-->")
                in_comment = not end
            elif m := next((m for m in CODE_OR_COMMENT.finditer(line) if m.group() == "<!--"), None):
                shown += line[:m.start()]
                line = line[m.end():]
                in_comment = True
            else:
                shown += line
                line = ""
        yield shown, False


def parse(text: str) -> tuple[dict[str, bool], list[str]]:
    """見出し (内容があれば真) と、チェックリストの項目を返す。コードの中の見出しと項目は数えない。"""
    sections: dict[str, bool] = {}
    items: list[str] = []
    heading = ""
    for line, in_code in visible_lines(text):
        if not in_code and (m := HEADING.match(line)):
            heading = m.group(1)
            sections.setdefault(heading, False)
            continue
        if not in_code and (m := ITEM.match(line)):
            items.append(m.group(1))
        if heading and line.strip():
            sections[heading] = True
    return sections, items


def run(context: Context) -> Iterator[Finding]:
    wanted, wanted_items = parse(context.read(TEMPLATE) or "")
    if not wanted:
        yield Finding("no sections found", TEMPLATE)
        return
    sections, items = parse(context.pr_body or "")
    for heading in wanted:
        if heading not in sections:
            yield Finding(f'The pull request body has no "## {heading}" section')
        elif not sections[heading]:
            yield Finding(f'The "## {heading}" section of the pull request body is empty')
    for item in wanted_items:
        if item not in items:
            yield Finding(f"The pull request body has no checklist item: {item}")


CHECK = Check("The pull request body follows the template", run, needs=frozenset({Input.PR_BODY}), docs=TEMPLATE)
