from checks.privacy_document import CHECK, DOCUMENT
from checklib.testing import RepositoryTestCase

GO = "backend/internal/infra/a/client.go"
PURPOSES = "backend/internal/lib/netactivity/purpose_enum.go"
TEXT = "既知（`api.known.jp`）\n"


class PrivacyDocumentTest(RepositoryTestCase):
    def test_findings(self) -> None:
        for name, path, before, after, want in [
            ("new host", GO, "", 'const u = "https://api.new.jp/v1"\n', ["api.new.jp"]),
            ("known host", GO, "", 'const u = "https://api.known.jp/v1"\n', []),
            ("parent of a known host", GO, "", 'const u = "https://known.jp"\n', ["known.jp"]),
            ("new purpose", PURPOSES, '\tPurposeA Purpose = "A"\n', '\tPurposeA   Purpose = "A"\n\tPurposeBcd Purpose = "B"\n',
             ["PurposeBcd"]),
            ("rewritten line", GO, 'get("https://api.new.jp/a")\n', 'getContext("https://api.new.jp/a")\n', []),
            ("removed host", GO, 'const u = "https://api.new.jp"\n', "", []),
            ("comment", GO, "", '// "https://api.new.jp"\n', []),
            ("example", GO, "", 'const u = "https://tuner.example.com"\n', []),
            ("test", "backend/a_test.go", "", 'const u = "https://api.new.jp"\n', []),
            ("development tool", "backend/internal/cmd/a/main.go", "", 'const u = "https://api.new.jp"\n', []),
        ]:
            with self.subTest(name):
                context = self.change({DOCUMENT: TEXT, path: before}, {path: after})
                messages = [f.message for f in CHECK.run(context)]
                self.assertEqual(len(want), len(messages), messages)
                for word, message in zip(want, messages, strict=True):
                    self.assertIn(word, message)

    def test_changed_document(self) -> None:
        context = self.change({DOCUMENT: TEXT}, {DOCUMENT: TEXT + "追記\n", GO: 'const u = "https://api.new.jp"\n'})
        self.assertEqual([], list(CHECK.run(context)))
