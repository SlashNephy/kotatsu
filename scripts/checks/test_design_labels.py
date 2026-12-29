import json

from checks.design_labels import CHECK, MESSAGES
from checklib import Context
from checklib.testing import RepositoryTestCase


class DesignLabelsTest(RepositoryTestCase):
    def findings(self, files: dict[str, str]) -> list[tuple[str, int]]:
        self.commit(files)
        return [(f.path, f.line) for f in CHECK.run(Context(self.root))]

    def test_labels(self) -> None:
        for label, found in {
            "消す": True,
            "選ぶのをやめる": True,
            "発行し直す": True,
            "プレビュー画像を作る": False,
            "録画予約を取り消す": False,
            "削除": False,
            "{{name}}を消す": False,
            "古い録画から、順に消す": False,
            "容量が足りなくなったときに、見終えた古い録画から順に消す": False,
        }.items():
            with self.subTest(label):
                messages = json.dumps({"a": {"b": label}}, ensure_ascii=False, indent=2)
                self.assertEqual([(MESSAGES, 3)] if found else [], self.findings({MESSAGES: messages}))

    def test_missing_messages(self) -> None:
        self.commit({"README.md": ""})
        self.assertEqual([MESSAGES], [f.path for f in CHECK.run(Context(self.root))])
