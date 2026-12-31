import contextlib
import io
import os
import sys
import unittest
from pathlib import Path
from unittest import mock

import repeat_changed_tests
from checklib.gitdiff import read_diff
from checklib.testing import RepositoryTestCase
from repeat_changed_tests import (
    GO_TESTS_PER_RUN,
    Target,
    all_go_tests,
    all_web_tests,
    excerpt,
    go_selection,
    go_tests,
    repeat,
    report,
    split,
    web_selection,
)

GO = """package a

import "os"
import (
\t"testing"
)

const limit = 1

func TestFirst(t *testing.T) {
\tif true {
\t}
}

func helper() {
}

func TestEmpty(t *testing.T) {}

// TestLast は最後のテスト。
func TestLast(t *testing.T) {
}
"""


class GoTestsTest(unittest.TestCase):
    def test_functions_of_lines(self) -> None:
        every = ["TestFirst", "TestEmpty", "TestLast"]
        for name, lines, want in [
            ("関数の中", {11}, ["TestFirst"]),
            ("最初の行と最後の行", {10, 22}, ["TestFirst", "TestLast"]),
            ("1 行の関数", {18}, ["TestEmpty"]),
            ("補助の関数", {15}, every),
            ("関数の中と外", {11, 8}, every),
            ("足したテストと、その前の空行とコメント", {19, 20, 21, 22}, ["TestLast"]),
            ("import だけ", {3, 5}, []),
            ("import と関数の中", {3, 4, 5, 6, 11}, ["TestFirst"]),
            ("行を消しただけ", {0}, every),
        ]:
            with self.subTest(name):
                self.assertEqual(want, go_tests(GO, lines))

    def test_build_constraint(self) -> None:
        text = "//go:build linux\n\nfunc TestA(t *testing.T) {\n}\n"
        self.assertEqual(["TestA"], go_tests(text, {1}))

    def test_test_main(self) -> None:
        text = "func TestMain(m *testing.M) {\n}\nfunc TestA(t *testing.T) {\n}\n"
        self.assertEqual(["TestA"], go_tests(text, {1}))


class SelectionTest(RepositoryTestCase):
    def test_changed_tests(self) -> None:
        base = self.commit({
            "backend/a/a_test.go": GO, "backend/a/gone_test.go": GO, "frontend/src/gone.test.ts": "1\n",
            "frontend/src/same.test.ts": "1\n",
        })
        self.commit({
            "backend/a/a_test.go": GO.replace("if true", "if false"),
            "backend/a/gone_test.go": None,
            "backend/a/a.go": "package a\n",
            "backend/b/b_test.go": "func TestB(t *testing.T) {\n}\n",
            "backend/b/mock_c_test.go": "func TestC(t *testing.T) {\n}\n",
            "frontend/src/gone.test.ts": None,
            "frontend/src/routes/-a.test.tsx": "1\n",
            "frontend/src/a.tsx": "1\n",
            "frontend/e2e/stack/a.spec.ts": "1\n",
        })
        diff = read_diff(self.root, base)
        self.assertEqual({"a": ["TestFirst"], "b": ["TestB"]}, go_selection(self.root, diff))
        self.assertEqual(["src/routes/-a.test.tsx"], web_selection(self.root, diff))

    def test_all_tests(self) -> None:
        self.commit({
            "backend/a/a_test.go": GO, "backend/a/helper_test.go": "package a\n", "backend/b/helper_test.go": "package b\n",
            "frontend/src/a/b.test.ts": "1\n", "frontend/src/c.test.tsx": "1\n", "frontend/src/c.tsx": "1\n",
        })
        self.assertEqual({"a": ["TestFirst", "TestEmpty", "TestLast"]}, all_go_tests(self.root))
        self.assertEqual(["src/a/b.test.ts", "src/c.test.tsx"], all_web_tests(self.root))

    def test_split(self) -> None:
        for count, parts in ((1, 1), (GO_TESTS_PER_RUN, 1), (GO_TESTS_PER_RUN + 1, 2), (3 * GO_TESTS_PER_RUN, 3)):
            with self.subTest(count=count):
                names = [f"Test{i}" for i in range(count)]
                result = split(names)
                self.assertEqual(parts, len(result))
                self.assertLessEqual(max(map(len, result)), GO_TESTS_PER_RUN)
                self.assertEqual(sorted(names), sorted(name for part in result for name in part))

    def test_helper_without_tests(self) -> None:
        base = self.commit({"backend/a/a_test.go": GO, "backend/a/helper_test.go": "package a\n"})
        for name, text in [("補助の関数", "package a\n\nfunc help() {\n}\n"), ("TestMain", "package a\n\nfunc TestMain(m *testing.M) {\n}\n")]:
            with self.subTest(name):
                self.commit({"backend/a/helper_test.go": text})
                selected = go_selection(self.root, read_diff(self.root, base))
                self.assertEqual({"a": ["TestEmpty", "TestFirst", "TestLast"]}, selected)


class RepeatTest(unittest.TestCase):
    def target(self, code: str) -> Target:
        return Target("target", [sys.executable, "-c", code], Path.cwd())

    def test_counts_failures(self) -> None:
        passing, failing = self.target("pass"), self.target("print('reason'); exit(1)")
        repeat([passing, failing], runs=3, seconds=60, jobs=2)
        self.assertEqual((3, []), (passing.runs, passing.outputs))
        self.assertEqual((3, ["reason\n"] * 3), (failing.runs, failing.outputs))

    def test_crash_is_not_a_failure(self) -> None:
        crash = "Worker exited unexpectedly with signal SIGSEGV"
        crashed = self.target(f"print({crash!r}); exit(1)")
        failed = self.target(f"print({crash!r}); print('      Tests  1 failed | 2 passed (3)'); exit(1)")
        repeat([crashed, failed], runs=1, seconds=60, jobs=1)
        self.assertEqual((1, 0), (crashed.crashes, len(crashed.outputs)))
        self.assertEqual((0, 1), (failed.crashes, len(failed.outputs)))

    def test_hang_after_crash_is_a_failure(self) -> None:
        target = self.target("print('Worker exited unexpectedly with signal SIGSEGV', flush=True); import time; time.sleep(60)")
        with mock.patch.object(repeat_changed_tests, "RUN_TIMEOUT", -29):
            repeat([target], runs=1, seconds=60, jobs=1)
        self.assertEqual((0, 1), (target.crashes, len(target.outputs)))
        self.assertIn("did not finish in time", target.outputs[0])

    def test_removes_colors(self) -> None:
        target = self.target("print('\\x1b[41m\\x1b[1m FAIL \\x1b[22m\\x1b[49m src/a.test.ts'); exit(1)")
        repeat([target], runs=1, seconds=60, jobs=1)
        self.assertEqual([" FAIL  src/a.test.ts\n"], target.outputs)

    def test_excerpt(self) -> None:
        dump = "goroutine 1 [running]:\n" * 200
        for name, output, first in [
            ("時間切れ", f"ok\npanic: test timed out after 15m0s\n\trunning tests:\n\t\tTestA (15m0s)\n{dump}", "panic: test timed out after 15m0s"),
            ("ほかの失敗", f"{dump}--- FAIL: TestA (0.10s)\n", "goroutine 1 [running]:"),
        ]:
            with self.subTest(name):
                lines = excerpt(output).splitlines()
                self.assertEqual((80, first), (len(lines), lines[0]))
                self.assertIn("TestA", "".join(lines))

    def test_stops_at_the_time_limit(self) -> None:
        target = self.target("exit(1)")
        repeat([target], runs=3, seconds=0, jobs=1)
        self.assertEqual((0, []), (target.runs, target.outputs))


class ReportTest(unittest.TestCase):
    def test_failed_tests(self) -> None:
        go = "--- FAIL: TestA (0.10s)\n    --- FAIL: TestA/case (0.10s)\nFAIL\n"
        web = " FAIL  src/a.test.ts > 画面 > a | b\nError: x\n"
        for name, outputs, want in [
            ("Go", [go, "--- FAIL: TestA (0.20s)\n"], "| target | 3 | 2 | 0 | ` TestA ` (2)<br>` TestA/case ` (1) |"),
            ("Vitest", [web], "| target | 3 | 1 | 0 | ` 画面 > a \\| b ` (1) |"),
            ("流していない", [], "| target | not run | 0 | 0 |  |"),
        ]:
            with self.subTest(name):
                target = Target("target", [], Path.cwd(), runs=3 if outputs else 0, outputs=outputs)
                self.assertEqual(want, report([target]).splitlines()[-1])


class MainTest(RepositoryTestCase):
    def run_main(self, code: str) -> tuple[int, str]:
        target = Target("target", [sys.executable, "-c", code], Path.cwd())
        out = io.StringIO()
        with (
            mock.patch.object(repeat_changed_tests, "web_targets", return_value=[target]),
            mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": ""}),
            contextlib.redirect_stdout(out),
        ):
            return repeat_changed_tests.main(["web", "--base", "HEAD", "--runs", "2", "--jobs", "1"], self.root), out.getvalue()

    def test_exit_code(self) -> None:
        self.assertEqual(0, self.run_main("pass")[0])
        code, output = self.run_main("print('reason'); exit(1)")
        self.assertEqual(1, code)
        self.assertIn("reason", output)
        self.assertIn("| target | 2 | 2 | 0 |  |", output)

    def test_every_run_crashes(self) -> None:
        self.assertEqual(1, self.run_main("print('Worker exited unexpectedly with signal SIGSEGV'); exit(1)")[0])

    def test_selection(self) -> None:
        # 変えたテストがない PR で、すべてのテストを流さない
        self.commit({"frontend/src/a.test.ts": "1\n"})
        self.commit({"frontend/src/a.ts": "1\n"})
        for name, arguments, want in [("変えたテスト", ["--base", "HEAD^1"], []), ("すべてのテスト", ["--all"], ["src/a.test.ts"])]:
            with (
                self.subTest(name),
                mock.patch.object(repeat_changed_tests, "web_targets", return_value=[]) as targets,
                contextlib.redirect_stdout(io.StringIO()),
            ):
                self.assertEqual(0, repeat_changed_tests.main(["web", *arguments], self.root))
                targets.assert_called_once_with(self.root, want)
