from checks.list_suppressions import CHECK
from checklib import Result
from checklib.testing import RepositoryTestCase


class ListSuppressionsTest(RepositoryTestCase):
    def result(self, before: dict[str, str | None], after: dict[str, str | None]) -> Result:
        result = CHECK.run(self.change(before, after))
        assert isinstance(result, Result)
        return result

    def test_added_suppressions(self) -> None:
        for path, line in [
            ("a.go", "x() //nolint:errcheck // 理由"),
            ("a_test.go", 't.Skip("later")'),
            ("a.ts", "// oxlint-disable-next-line no-console"),
            ("a.test.ts", "test.skip('x', () => {});"),
            ("a.rs", "#[allow(dead_code)]"),
            ("a.sh", "# shellcheck disable=SC2086"),
        ]:
            with self.subTest(path):
                result = self.result({path: "first\n"}, {path: f"first\n{line}\n"})
                self.assertEqual([(path, 2, line)], [(f.path, f.line, f.text) for f in result.findings])
                self.assertIn(f"{path}:2", result.comment)
                self.assertIn(line, result.summary)

    def test_ignored_changes(self) -> None:
        for name, path, before, after in [
            ("rewritten line", "a.go", "x() //nolint:errcheck\n", "y() //nolint:errcheck\n"),
            ("removed rule", "a.go", "x() //nolint:errcheck,gosec\n", "x() //nolint:gosec\n"),
            ("documentation", "a.md", "", "//nolint:errcheck\n"),
            ("generated file", "generated/a.go", "", "//nolint:errcheck\n"),
            ("config version", "mise.toml", 'go = "1.27.4"\n', 'go = "1.27.5"\n'),
            ("config comment", "mise.toml", "# a\n", "# b\n"),
        ]:
            with self.subTest(name):
                self.assertEqual(Result(), self.result({path: before}, {path: after}))

    def test_added_rule_is_listed(self) -> None:
        result = self.result({"a.go": "x() //nolint:errcheck\n"}, {"a.go": "x() //nolint:errcheck,gosec\n"})
        self.assertEqual(1, len(list(result.findings)))

    def test_config_changes(self) -> None:
        path = "backend/.golangci.yaml"
        result = self.result({path: "enable:\n  - errcheck\n"}, {path: "enable:\n"})
        self.assertEqual([path], [f.path for f in result.findings])
        self.assertIn("-  - errcheck", result.summary)
        self.assertIn(path, result.comment)

    def test_renamed_config(self) -> None:
        body = "".join(f"rule{i}: true\n" for i in range(20))
        result = self.result({"backend/.golangci.yaml": body}, {"backend/.golangci.yaml": None, "backend/old.yaml": body})
        self.assertEqual(["backend/.golangci.yaml"], [f.path for f in result.findings])
