"""画面のテストの MantineProvider に env="test" が付いていることを確認する (docs/testing.md)。

付けないと、開いたメニューやダイアログを探すテストが、重い CI でたまに落ちる。
jsdom では要素の大きさがすべて 0 になり、Mantine は開く元の要素が画面の外にあるとみなして、開いたものを隠すためである。
文字列の中の < や > までは読み解かない。
"""

import re
from collections.abc import Iterator

from checklib import Check, Context, Finding

# テストのファイルと、テストが使う共通の部品 (frontend/src/test/)。
TEST_FILE = re.compile(r"^frontend/src/(?:test/.+|.+\.test)\.tsx$")
# 属性の値の {...} の中には、アロー関数の => のように > を含むことがあるので、{...} を 1 つのまとまりとして読む。
PROVIDER = re.compile(r"<MantineProvider\b(?:[^>{]|\{(?:[^{}]|\{[^{}]*\})*\})*>")
TEST_ENV = re.compile(r"(?<![\w-])env=(?:\"test\"|'test'|\{\s*[\"']test[\"']\s*\})")


def run(context: Context) -> Iterator[Finding]:
    for path in context.files:
        # 消してまだコミットしていないファイルも一覧に入るので、あるものだけを見る
        if not TEST_FILE.match(path) or not (context.root / path).exists():
            continue
        text = context.read(path) or ""
        for tag in PROVIDER.finditer(text):
            if not TEST_ENV.search(tag.group()):
                line = text.count("\n", 0, tag.start()) + 1
                yield Finding('add env="test" to MantineProvider', path, line)


CHECK = Check('MantineProvider in the frontend tests has env="test"', run, docs="docs/testing.md")
