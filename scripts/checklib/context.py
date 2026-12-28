"""検査に渡す入力。"""

import subprocess
from dataclasses import dataclass
from functools import cached_property
from pathlib import Path

from checklib.gitdiff import Diff, read_diff
from checklib.model import Input


@dataclass
class Context:
    """検査に渡す入力。差分とファイルの一覧は、使う検査があるときに 1 回だけ読む。"""

    root: Path
    # 比較の元のコミット。なければ None
    base: str | None = None
    # PR の本文。なければ None
    pr_body: str | None = None

    def has(self, wanted: Input) -> bool:
        match wanted:
            case Input.DIFF:
                return self.base is not None
            case Input.PR_BODY:
                return self.pr_body is not None

    @cached_property
    def diff(self) -> Diff:
        """比較の元のコミットから HEAD までの差分。needs に Input.DIFF を書いた検査だけが使う。"""
        if self.base is None:
            raise RuntimeError("the check reads the diff but does not declare Input.DIFF in needs")
        return read_diff(self.root, self.base)

    @cached_property
    def files(self) -> list[str]:
        """git が管理するファイルと、まだ追跡していないファイル (.gitignore の対象を除く) のパス。"""
        out = subprocess.run(
            ["git", "-C", str(self.root), "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
            check=True, capture_output=True, text=True, encoding="utf-8",
        ).stdout
        return sorted(set(filter(None, out.split("\0"))))

    def read(self, path: str) -> str | None:
        """作業ツリーのファイルの内容。消したファイル、サブモジュール、テキストでないファイルなら None を返す。"""
        try:
            return (self.root / path).read_text(encoding="utf-8")
        except (FileNotFoundError, IsADirectoryError, UnicodeDecodeError):
            return None
