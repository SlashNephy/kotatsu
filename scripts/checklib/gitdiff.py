"""比較の元のコミットから HEAD までの差分を読む。"""

import re
import subprocess
from dataclasses import dataclass, field
from pathlib import Path
from typing import NamedTuple

# 生成物とビルドした成果物。人が書いた行だけを見る検査で除く
GENERATED = re.compile(
    r"(^|/)(generated|testdata|node_modules|__generated__)/"
    r"|\.gen\.|_gen\.go$|_enum\.go$|/sqlc/"
    r"|(^|/)mock_\w+_test\.go$"
    r"|^frontend/(public|vendor/.+/dist)/"
)

HUNK = re.compile(r"^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@")


class Hunk(NamedTuple):
    """1 つの変更箇所。行の番号と内容の組を、消した行と足した行に分けて持つ。"""

    removed: list[tuple[int, str]]
    added: list[tuple[int, str]]


@dataclass
class Diff:
    # ファイルごとの変更箇所。消したファイルは元のパスで持つ
    hunks: dict[str, list[Hunk]] = field(default_factory=dict)
    # 名前を変えたファイルの、元のパスと新しいパスの組
    renames: dict[str, str] = field(default_factory=dict)
    # 新しく足したファイル。名前を変えただけのファイルは入らない
    added_files: list[str] = field(default_factory=list)
    # 変えた、足した、消した、名前を変えたファイルのすべて (名前を変えたものは両方のパス)
    changed_files: set[str] = field(default_factory=set)


def _git_diff(root: Path, base: str, *options: str) -> str:
    # 手元の git の設定 (パスの引用、接頭辞、外部の diff) で、差分の形が変わらないようにする。
    # ファイルを移しただけの変更を足した行と数えないよう、名前の変更を検出する
    return subprocess.run(
        ["git", "-C", str(root), "-c", "core.quotePath=false", "diff", "--no-ext-diff", "--no-textconv",
         "--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--find-renames", *options, base, "HEAD"],
        check=True, stdout=subprocess.PIPE,
    ).stdout.decode("utf-8", errors="replace")


def read_diff(root: Path, base: str) -> Diff:
    """base から HEAD までの差分を返す。コミットしていない変更は見ない。"""
    diff = Diff()
    fields = iter(_git_diff(root, base, "--name-status", "-z").split("\0"))
    for status in fields:
        if not status:
            continue
        path = next(fields)
        diff.changed_files.add(path)
        if status.startswith("R"):
            diff.renames[path] = next(fields)
            diff.changed_files.add(diff.renames[path])
        elif status == "A":
            diff.added_files.append(path)

    path = ""
    in_header = False
    old = new = 0
    for line in _git_diff(root, base, "-U0", "--inter-hunk-context=0").split("\n"):
        # ファイルの見出しは diff --git から最初の @@ までの間だけにある。内容の行が「++ 」で始まっても、見出しと取り違えない
        if line.startswith("diff --git "):
            in_header, path = True, ""
        elif in_header and line.startswith(("--- a/", "+++ b/")):
            # 空白を含むパスには、git が末尾にタブを付ける
            path = line[6:].rstrip("\t")
        elif m := HUNK.match(line):
            in_header = False
            old, new = int(m.group(1)), int(m.group(2))
            diff.hunks.setdefault(path, []).append(Hunk([], []))
        elif in_header:
            continue
        elif line.startswith("-"):
            diff.hunks[path][-1].removed.append((old, line[1:].rstrip("\r")))
            old += 1
        elif line.startswith("+"):
            diff.hunks[path][-1].added.append((new, line[1:].rstrip("\r")))
            new += 1
    return diff
