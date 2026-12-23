"""検査のテストで使う、使い捨ての git リポジトリ。"""

import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from checklib.context import Context


class RepositoryTestCase(unittest.TestCase):
    """空のリポジトリを root に作る。base に変更前の、commit を重ねた HEAD に変更後のファイルを置く。"""

    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        # 手元の git の設定 (コミットの署名、フックなど) と、フックの中で流したときの GIT_DIR を使わせない
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")} | {
            "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "test", "GIT_AUTHOR_EMAIL": "test@example.com",
            "GIT_COMMITTER_NAME": "test", "GIT_COMMITTER_EMAIL": "test@example.com",
        }
        patcher = mock.patch.dict(os.environ, env, clear=True)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.git("init", "-q", "-b", "main")
        self.commit({})

    def git(self, *args: str) -> str:
        return subprocess.run(
            ["git", "-C", str(self.root), *args], check=True, capture_output=True, text=True,
        ).stdout.strip()

    def commit(self, files: dict[str, str | None]) -> str:
        """ファイルを書いて (None なら消して) コミットし、そのコミットを返す。"""
        for path, text in files.items():
            target = self.root / path
            if text is None:
                target.unlink()
                continue
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(text, encoding="utf-8")
        self.git("add", "-A")
        self.git("commit", "-q", "--allow-empty", "-m", "test")
        return self.git("rev-parse", "HEAD")

    def change(self, before: dict[str, str | None], after: dict[str, str | None]) -> Context:
        """before から after に変えた PR を作り、検査に渡す入力を返す。"""
        base = self.commit(before)
        self.commit(after)
        return Context(self.root, base=base)
