"""見出し、余白、太さ、ボタンの種類を、デザインシステムの決まりのとおりに書いているかを確認する (#2980、docs/design-system/README.md)。

部品に直接書いた属性だけを見る。style、CSS、変数を経由して渡した値は見つけられない。
"""

import re
from collections.abc import Iterator

from checklib import GENERATED, Check, Context, Finding

SOURCE = re.compile(r"^frontend/src/.*\.tsx$")
TEST = re.compile(r"\.(?:test|stories)\.tsx$")
FUTON = "frontend/src/futon/"
# ヘッダーに出すアプリの名前は、画面の見出しではない
LOGO = "frontend/src/routes/__root.tsx"
# 映像の上に重ねる操作では、白いボタンを使う
OVER_VIDEO = "frontend/src/yunomi/"

TITLE = re.compile(r"<Title(?=[\s/>])")
WEIGHT = re.compile(r"""\sfw=(?:["'](\d+)["']|(?=\{))""")
WEIGHTS = {"400", "700"}
SPACING = re.compile(
    r"\s(?:gap|rowGap|columnGap|spacing|verticalSpacing|horizontalSpacing|padding|[mp][tblrxyse]?)=(?=\{)"
)
# 属性の値そのもの、オブジェクトの値、三項演算子の値になっている数値
NUMBER = re.compile(r"(?:^\{|[?:])\s*(-?\d+(?:\.\d+)?)(?=\s*[,:}])")
STEPS = {"0", "2", "4", "6"}
BUTTON = re.compile(r"<Button(?=[\s/>])")
ELEMENT = re.compile(r"<[A-Za-z>]")
VARIANT = re.compile(r"""\svariant=(?:["'](\w+)["']|(?=\{))""")
# 三項演算子の条件にある文字列は、種類ではない
VARIANT_VALUE = re.compile(r"""(?:^\{|[?:])\s*["'](\w+)["']""")
VARIANTS = {"filled", "light", "default", "subtle"}


def braces(text: str, start: int) -> str:
    """start の { から、対になる } までを返す。"""
    depth = 0
    for index in range(start, len(text)):
        if text[index] == "{":
            depth += 1
        elif text[index] == "}":
            depth -= 1
            if depth == 0:
                return text[start : index + 1]
    return text[start:]


def own_attributes(text: str, start: int) -> str:
    """start から始まるタグを、その終わりの > まで返す。属性の値に書いた別の部品は、同じ長さの空白に替える。"""
    index = start
    quote = ""
    out = []
    while index < len(text):
        char = text[index]
        if quote:
            quote = "" if char == quote else quote
        elif char in "\"'":
            quote = char
        elif char == ">":
            break
        elif char == "{":
            value = braces(text, index)
            out.append(re.sub(r"[^\n]", " ", value) if ELEMENT.search(value) else value)
            index += len(value)
            continue
        out.append(char)
        index += 1
    return "".join(out)


def variants(tag: str) -> Iterator[tuple[int, str]]:
    for match in VARIANT.finditer(tag):
        if match[1]:
            yield match.start(), match[1]
        else:
            for value in VARIANT_VALUE.findall(braces(tag, match.end())):
                yield match.start(), value


def problems(path: str, text: str) -> Iterator[tuple[int, str]]:
    """違反を、位置と直し方の組で返す。"""
    if not path.startswith(FUTON):
        if path != LOGO:
            for match in TITLE.finditer(text):
                yield match.start(), "Use PageTitle, SectionTitle, CardTitle or SubTitle instead of Title"
        for match in WEIGHT.finditer(text):
            for weight in [match[1]] if match[1] else NUMBER.findall(braces(text, match.end())):
                if weight not in WEIGHTS:
                    yield match.start() + 1, f"Use the weight 700 or the default instead of {weight}; 500 is only for the program marks"
    for match in SPACING.finditer(text):
        for number in NUMBER.findall(braces(text, match.end())):
            if number not in STEPS:
                yield match.start() + 1, f"Use a named step or 0, 2, 4, 6 for the spacing instead of {number}"
    allowed = VARIANTS | ({"white"} if path.startswith(OVER_VIDEO) else set())
    for match in BUTTON.finditer(text):
        for offset, value in variants(own_attributes(text, match.start())):
            if value not in allowed:
                yield match.start() + offset + 1, f"Use filled, light, default or subtle for the button instead of {value}"


def run(context: Context) -> Iterator[Finding]:
    for path in context.files:
        if not SOURCE.search(path) or TEST.search(path) or GENERATED.search(path):
            continue
        text = context.read(path) or ""
        lines = text.splitlines()
        for offset, message in sorted(problems(path, text)):
            number = text.count("\n", 0, offset) + 1
            yield Finding(message, path, number, lines[number - 1].strip())


CHECK = Check("Screens use the headings, spacing and buttons of the design system", run, docs="docs/design-system/README.md")
