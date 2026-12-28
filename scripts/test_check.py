import contextlib
import io
import os
import unittest
from collections.abc import Iterator
from unittest import mock

import check
from checklib import Check, Context, Finding, Input, Result
from checklib.testing import RepositoryTestCase


def broken(_: Context) -> Iterator[Finding]:
    yield Finding("found before the error")
    raise RuntimeError("boom")


PASS = Check("Passes", lambda _: [])
FAIL = Check("Fails", lambda _: [Finding("bad: 100%", "a,b.txt", 3, "the line")], docs="AGENTS.md")
WARN = Check("Warns", lambda _: [Finding("look")], report_only=True)
BROKEN = Check("Breaks", broken)
DIFF = Check("Reads the diff", lambda c: [Finding("changed", p) for p in c.diff.changed_files], frozenset({Input.DIFF}))
BODY = Check("Reads the body", lambda c: [Finding(c.pr_body or "")], frozenset({Input.PR_BODY}))


class DiscoverTest(unittest.TestCase):
    def test_names_and_skipped_modules(self) -> None:
        found = check.discover()
        self.assertIn("spec-references", found)
        self.assertEqual([], [name for name in found if name.startswith("test") or "_" in name])

    def test_module_without_check(self) -> None:
        with mock.patch.object(check.importlib, "import_module", return_value=object()):
            with self.assertRaisesRegex(TypeError, "must define CHECK"):
                check.discover()


class MainTest(RepositoryTestCase):
    def run_main(self, available: dict[str, Check], *args: str) -> tuple[int, str]:
        out = io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
            try:
                code = check.main(args, available, self.root)
            except SystemExit as e:
                code = int(e.code or 0)
        return code, out.getvalue()

    def test_exit_code(self) -> None:
        for name, available, want in [
            ("no checks", {}, 0),
            ("passed", {"pass": PASS}, 0),
            ("report only", {"warn": WARN}, 0),
            ("failed", {"fail": FAIL, "pass": PASS}, 1),
            ("errored", {"broken": BROKEN}, 1),
            ("skipped", {"diff": DIFF, "body": BODY}, 0),
        ]:
            with self.subTest(name):
                self.assertEqual(want, self.run_main(available, "--no-base")[0])

    def test_remaining_checks_run_after_a_failure(self) -> None:
        code, out = self.run_main({"broken": BROKEN, "fail": FAIL, "warn": WARN}, "--no-base")
        self.assertEqual(1, code)
        self.assertIn("RuntimeError: boom", out)
        self.assertIn("::error file=a%2Cb.txt,line=3,title=fail::bad: 100%25", out)
        self.assertIn("::warning title=warn::look", out)
        # 最後に、落ちた決まりだけを並べる
        self.assertEqual(["- broken: Breaks", "- fail: Fails"], out.splitlines()[-2:])

    def test_missing_input_is_reported_as_skipped(self) -> None:
        _, out = self.run_main({"body": BODY}, "--no-base")
        self.assertIn("skipped (needs a pull request body (--pr-body))", out)
        self.assertIn("0 passed, 0 reported, 1 skipped", out)

    def test_selects_checks_by_name(self) -> None:
        self.assertEqual(0, self.run_main({"fail": FAIL, "pass": PASS}, "--no-base", "pass")[0])
        code, out = self.run_main({"pass": PASS}, "--no-base", "typo")
        self.assertEqual(2, code)
        self.assertIn("unknown check: typo", out)

    def test_unknown_base_stops(self) -> None:
        self.assertEqual(0, self.run_main({"pass": PASS}, "--base", "missing")[0])
        code, out = self.run_main({"diff": DIFF}, "--base", "missing")
        self.assertEqual(2, code)
        self.assertIn("cannot compare HEAD with missing", out)

    def test_changes_of_an_advanced_base_are_ignored(self) -> None:
        self.git("switch", "-q", "-c", "topic")
        self.commit({"topic.txt": "1\n"})
        self.git("switch", "-q", "main")
        self.commit({"main.txt": "1\n"})
        self.git("switch", "-q", "topic")
        _, out = self.run_main({"diff": DIFF}, "--base", "main")
        self.assertIn("topic.txt", out)
        self.assertNotIn("main.txt", out)

    def test_pull_request_body_is_passed(self) -> None:
        body = self.root / "body.md"
        body.write_text("本文", encoding="utf-8")
        code, out = self.run_main({"body": BODY}, "--no-base", "--pr-body", str(body))
        self.assertEqual(1, code)
        self.assertIn("本文", out)

    def test_step_summary(self) -> None:
        custom = Check("Custom", lambda _: Result([Finding("x")], summary="### Custom summary"), report_only=True)
        path = self.root / "summary.md"
        with mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(path)}):
            self.run_main({"custom": custom, "fail": FAIL}, "--no-base")
        text = path.read_text(encoding="utf-8")
        self.assertIn("| fail | Fails | failed (1) |", text)
        self.assertIn("- ` a,b.txt:3 `: bad: 100%", text)
        self.assertIn("### Custom summary", text)

    def test_comments(self) -> None:
        available = {
            "found": Check("F", lambda _: Result([Finding("x")], comment="body\n"), report_only=True, comments=True),
            "empty": Check("E", lambda _: Result(), comments=True),
            "none": PASS,
            "broken": Check("B", broken, comments=True),
            "skipped": Check("S", lambda _: Result(), frozenset({Input.DIFF}), comments=True),
        }
        directory = self.root / "comments"
        self.run_main(available, "--no-base", "--comment-dir", str(directory))
        got = {p.name: p.read_text(encoding="utf-8") for p in directory.iterdir()}
        self.assertEqual({"found.md": "<!-- found -->\nbody\n", "empty.md": ""}, got)
