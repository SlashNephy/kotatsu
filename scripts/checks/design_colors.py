"""画面の色に、デザインシステムで使わない green と blue を使っていないかを確認する (#2976、docs/design-system/README.md)。

属性 (color、c、bg) と CSS の変数だけを見る。変数や定数を経由して渡した色は見つけられない。
"""

import re
from collections.abc import Iterator

from checklib import GENERATED, Check, Context, Finding

SOURCE = re.compile(r"^frontend/src/.*\.(?:tsx|css)$")
TEST = re.compile(r"\.(?:test|stories)\.tsx$")
COLOR = re.compile(
    r"""\b(?:color|c|bg)=(?:["'](?:green|blue)\b|\{[^}]*["'](?:green|blue)(?:\.\d)?["'])|--mantine-color-(?:green|blue)-"""
)


def run(context: Context) -> Iterator[Finding]:
    for path in context.files:
        if not SOURCE.search(path) or TEST.search(path) or GENERATED.search(path):
            continue
        for number, line in enumerate((context.read(path) or "").splitlines(), 1):
            if COLOR.search(line):
                yield Finding("Use the colors of the design system instead of green and blue", path, number, line.strip())


CHECK = Check("Screens do not use green and blue", run, docs="docs/design-system/README.md")
