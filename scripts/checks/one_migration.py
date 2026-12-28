"""1 つの PR で足すマイグレーションのファイルが、1 つまでであることを確認する (#2979、AGENTS.md)。

名前を変えただけのファイル (main と衝突して、後の時刻に改名したもの) は、足したものと数えない。
"""

import re
from collections.abc import Iterator

from checklib import Check, Context, Finding, Input

MIGRATION = re.compile(r"^backend/db/migrations/[^/]+\.sql$")


def run(context: Context) -> Iterator[Finding]:
    added = sorted(path for path in context.diff.added_files if MIGRATION.search(path))
    # 1 つ目は決まりのとおりなので、2 つ目からを出す
    for path in added[1:]:
        yield Finding(f"Merge this migration into {added[0]}; a pull request adds at most one migration file", path)


CHECK = Check("A pull request adds at most one migration file", run, needs=frozenset({Input.DIFF}), docs="AGENTS.md")
