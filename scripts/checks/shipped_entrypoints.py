"""backend/cmd/ に、配布するエントリーポイントだけがあることを確認する (#2979、AGENTS.md、設計書 11.5)。

配布するものは、GoReleaser がビルドするもの (.goreleaser.yaml の main) とする。
"""

import re
from collections.abc import Iterator

from checklib import Check, Context, Finding

CONFIG = ".goreleaser.yaml"
DIRECTORY = "backend/cmd/"
MAIN = re.compile(r"^\s*(?:-\s+)?main:\s*[\"']?(?:\./)?(?:backend/)?cmd/([^/\s\"'#]+)", re.MULTILINE)


def run(context: Context) -> Iterator[Finding]:
    shipped = set(MAIN.findall(context.read(CONFIG) or ""))
    if not shipped:
        yield Finding(f"no entry points under {DIRECTORY} found", CONFIG)
        return
    seen = set()
    for path in context.files:
        if not path.startswith(DIRECTORY):
            continue
        name = path.removeprefix(DIRECTORY).split("/")[0]
        # 消してまだコミットしていないファイルも一覧に入るので、あるものだけを見る
        if name in shipped or name in seen or not (context.root / path).exists():
            continue
        seen.add(name)
        yield Finding(f"{DIRECTORY}{name} is not shipped by {CONFIG}; move it to backend/internal/cmd/", path)


CHECK = Check(f"{DIRECTORY} contains only the shipped entry points", run, docs="AGENTS.md")
