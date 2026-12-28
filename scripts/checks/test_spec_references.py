from checks.spec_references import CHECK, SPEC
from checklib import Context
from checklib.testing import RepositoryTestCase

# この検査はこのファイルも見るので、例の参照が指摘されないよう、行の中に参照の形を書かずに組み立てる
S = "設計" + "書"

SPEC_TEXT = """# Spec
## 5. 録画
### 5.5 録画の状態
### 同じ見出し
### 同じ見出し
## 付録 A. 既定値の一覧
```
## 9. コードの中
```
"""


class SpecReferencesTest(RepositoryTestCase):
    def findings(self, text: str, path: str = "docs/a.md") -> list[str]:
        self.commit({SPEC: SPEC_TEXT, path: text})
        return [f.message for f in CHECK.run(Context(self.root)) if f.path == path]

    def test_valid_references(self) -> None:
        for text in [
            "", f"{S} 5.5", f"{S} 5 章", f"{S} 付録 A", f"{S} 5.5、付録 A", f"{S} 5.5、#12、5.5",
            f"[{S} 5.5]({SPEC}#55-録画の状態)", f"{SPEC}#同じ見出し-1", f"{S}を読む",
        ]:
            with self.subTest(text):
                self.assertEqual([], self.findings(text))

    def test_broken_references(self) -> None:
        for text, want in [
            (f"{S} 5.6", 'section "5.6" does not exist'),
            (f"{S} 9 章", 'section "9 章" does not exist'),
            (f"{S} 5.5、5.9", 'section "5.9" does not exist'),
            (f"{S}の5.5", "write the reference as described"),
            (f"{SPEC}#56-なし", 'anchor "#56-なし" does not exist'),
            (f"{SPEC}#同じ見出し-2", 'anchor "#同じ見出し-2" does not exist'),
        ]:
            with self.subTest(text):
                got = self.findings(text)
                self.assertEqual(1, len(got), got)
                self.assertIn(want, got[0])

    def test_untracked_files_are_checked(self) -> None:
        self.commit({SPEC: SPEC_TEXT})
        (self.root / "new.go").write_text(f"// {S} 7.7\n", encoding="utf-8")
        self.assertEqual([("new.go", 1)], [(f.path, f.line) for f in CHECK.run(Context(self.root))])

    def test_missing_specification(self) -> None:
        self.assertEqual(["no numbered sections found"], [f.message for f in CHECK.run(Context(self.root))])
