from checks.pr_template import CHECK, TEMPLATE
from checklib import Context
from checklib.testing import RepositoryTestCase

TEXT = """## 変更

<!-- 理由 -->

## 検証結果

<!-- 結果
- [ ] コメントの中
-->

## チェックリスト

- [ ] 生成した
- [ ] 推敲した
"""
BODY = """## 変更

変えた。

## 検証結果

通った。

## チェックリスト

- [x] 生成した
- [ ] 推敲した
"""


class PRTemplateTest(RepositoryTestCase):
    def test_findings(self) -> None:
        self.commit({TEMPLATE: TEXT})
        for name, body, want in [
            ("follows the template", BODY, []),
            ("CRLF", BODY.replace("\n", "\r\n"), []),
            ("extra section and item", BODY + "- [x] 足した項目\n\n## 補足\n\n補足。\n", []),
            ("missing section", BODY.replace("## 検証結果", "### 検証結果"), ['no "## 検証結果"']),
            ("section in a code block", BODY.replace("## 検証結果", "```\n## 検証結果\n```"), ['no "## 検証結果"']),
            ("only a comment", BODY.replace("通った。", "<!-- 通った。 -->"), ['"## 検証結果" section of']),
            ("code block only", BODY.replace("通った。", "```\nok\n```"), []),
            ("comment marker in inline code", BODY.replace("変えた。", "`<!--` を探す。").replace("通った。", "<!-- 結果 -->\n通った。"), []),
            ("comment marker in a code block", BODY.replace("変えた。", "```\n<!--\n```").replace("通った。", "<!-- 結果 -->\n通った。"), []),
            ("inline code of three backquotes", BODY.replace("変えた。", "```foo``` を変えた。"), []),
            ("language name in a code block", BODY.replace("通った。", "~~~~\n~~~\n~~~~ text\n## 変更\n~~~~"), []),
            ("comment over lines", BODY.replace("通った。", "<!-- 通った。\n## 補足\n-->"), ['"## 検証結果" section of']),
            ("missing item", BODY.replace("- [ ] 推敲した\n", ""), ["推敲した"]),
            ("unedited template", TEXT, ['"## 変更" section of', '"## 検証結果" section of']),
            ("empty", "", ["変更", "検証結果", "チェックリスト", "生成した", "推敲した"]),
        ]:
            with self.subTest(name):
                messages = [f.message for f in CHECK.run(Context(self.root, pr_body=body))]
                self.assertEqual(len(want), len(messages), messages)
                for word, message in zip(want, messages, strict=True):
                    self.assertIn(word, message)

    def test_missing_template(self) -> None:
        self.assertEqual([TEMPLATE], [f.path for f in CHECK.run(Context(self.root, pr_body=BODY))])
