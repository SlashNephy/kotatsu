"""外部との通信を増やす変更で、docs/privacy.md も修正しているかを確認する (#2979、AGENTS.md)。

docs/privacy.md を変えていない PR で、サーバー (Go) の次の変更を探す。
- 外部との通信の用途 (netactivity.Purpose) を足した
- docs/privacy.md にないホストの URL を、文字列で足した

画面へのリンクのように通信しない URL にも当たるので、警告を出すだけにする。
今あるホストに送る内容を増やした変更、設定で決まる接続先、画面 (TypeScript) からの通信は見つけられない。
"""

import re
from collections.abc import Iterator

from checklib import Check, Context, Finding, Input

DOCUMENT = "docs/privacy.md"
SOURCE = re.compile(r"^backend/(?!internal/(?:cmd|testutil)/|lint/).*(?<!_test)\.go$")
# 用途の定数は生成物にあるので、生成物も見る
PURPOSE = re.compile(r"^\s*(Purpose\w+)\s+Purpose\s*=")
HOST = re.compile(r"[\"`]https?://([\w-]+(?:\.[\w-]+)+)")
COMMENT = re.compile(r"^\s*//")
# 通信に使わない名前空間の URL と、例示用のホスト
IGNORED_HOST = re.compile(r"^(?:schemas\.microsoft\.com|www\.w3\.org|(?:.+\.)?example\.(?:com|net|org)|[\d.]+)$")


def run(context: Context) -> Iterator[Finding]:
    if DOCUMENT in context.diff.changed_files:
        return
    document = context.read(DOCUMENT) or ""
    for path, hunks in sorted(context.diff.hunks.items()):
        if not SOURCE.search(path):
            continue
        for hunk in hunks:
            # 定数を足すと、gofmt が前後の行の空白を揃え直すことがある
            kept = {m.group(1) for _, text in hunk.removed if (m := PURPOSE.search(text))}
            # 前からあるホストの行を書き換えただけの変更は、通信を増やさない
            kept |= {host for _, text in hunk.removed if not COMMENT.search(text) for host in HOST.findall(text)}
            for number, text in hunk.added:
                if COMMENT.search(text):
                    continue
                if (m := PURPOSE.search(text)) and m.group(1) not in kept:
                    yield Finding(f"Describe the outbound traffic of {m.group(1)} in {DOCUMENT}", path, number, text.strip())
                for host in dict.fromkeys(HOST.findall(text)):
                    if host in kept or IGNORED_HOST.search(host):
                        continue
                    if not re.search(rf"(?<![\w.-]){re.escape(host)}(?![\w-])", document):
                        yield Finding(f"Describe {host} in {DOCUMENT} if the server connects to it", path, number, text.strip())


CHECK = Check(
    f"New outbound traffic is described in {DOCUMENT}", run,
    needs=frozenset({Input.DIFF}), report_only=True, docs="AGENTS.md",
)
