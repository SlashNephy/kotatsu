import contextlib
import io
import subprocess
import sys
import unittest
from pathlib import Path
from unittest import mock

import check_local
from check_local import ALL_PACKAGES, GoPackage, Runner, Step, select_packages
from checklib.testing import RepositoryTestCase


def package(name: str, deps: str = "", test_imports: str = "", embeds: str = "") -> GoPackage:
    return GoPackage(
        f"backend/{name}", name, frozenset(deps.split()), frozenset(test_imports.split()),
        frozenset(f"backend/{name}/{f}" for f in embeds.split()),
    )


PACKAGES = [
    package("db", embeds="migrations/1_init.sql"),
    package("domain"),
    package("usecase", deps="domain"),
    package("web", deps="domain usecase"),
    package("testutil", deps="db"),
    package("query", test_imports="testutil"),
]


class SelectPackagesTest(unittest.TestCase):
    def test_changed_packages_and_dependents(self) -> None:
        cases = [
            ("変えたパッケージに、直接と間接に依存するもの", ["backend/domain/a.go"], ["domain", "usecase", "web"]),
            ("ほかから import されないもの", ["backend/web/a.go"], ["web"]),
            ("テストのファイルは、そのパッケージだけ", ["backend/domain/a_test.go"], ["domain"]),
            ("埋め込んだファイルは、テストだけが間接に使うものも", ["backend/db/migrations/1_init.sql"], ["db", "query", "testutil"]),
            ("消したファイル", ["backend/usecase/deleted.go"], ["usecase", "web"]),
            ("画面のファイルと、生成の元のファイル", ["frontend/src/a.tsx", "backend/db/queries/a.sql", "backend/web/schema/a.graphqls"], []),
        ]
        for name, files, want in cases:
            with self.subTest(name):
                self.assertEqual(want, select_packages(files, PACKAGES, lambda _: self.fail("every file belongs to a package")))

    def test_files_without_package(self) -> None:
        files = ["backend/domain/a_test.go", "backend/testdata/ts/test.ts", "docs/spec.v1.md"]
        for affects_go, want in [(True, ALL_PACKAGES), (False, ["domain"])]:
            with self.subTest(affects_go=affects_go):
                asked: list[list[str]] = []
                got = select_packages(files, PACKAGES, lambda unknown: asked.append(unknown) or affects_go)
                self.assertEqual(want, got)
                self.assertEqual([files[1:]], asked)

    def test_deleted_package(self) -> None:
        self.assertEqual(ALL_PACKAGES, select_packages(["backend/gone/a.go"], PACKAGES, lambda _: True))


class ChangedFilesTest(RepositoryTestCase):
    def test_committed_and_uncommitted(self) -> None:
        self.commit({"kept": "0", "edited": "0", "old": "same\n" * 9, ".gitignore": "ignored\n"})
        self.git("switch", "-qc", "topic")
        self.commit({"committed": "1", "old": None, "new": "same\n" * 9})
        (self.root / "edited").write_text("1")
        (self.root / "日本語").write_text("1")
        (self.root / "ignored").write_text("1")
        # 比較の元だけが進んでも、その変更を数えない
        self.git("stash", "-qu")
        self.git("switch", "-q", "main")
        self.commit({"kept": "1"})
        self.git("switch", "-q", "topic")
        self.git("stash", "pop", "-q")
        self.assertEqual(["committed", "edited", "new", "old", "日本語"], check_local.changed_files(self.root, "main"))


class RunnerTest(RepositoryTestCase):
    def setUp(self) -> None:
        super().setUp()
        self.runner = Runner(self.root)
        self.out = io.StringIO()
        redirect = contextlib.redirect_stdout(self.out)
        redirect.__enter__()
        self.addCleanup(redirect.__exit__, None, None, None)

    def python(self, code: str) -> Step:
        return Step("step", [sys.executable, "-c", code])

    def test_run(self) -> None:
        self.assertTrue(self.runner.run(self.python("print('noise')")))
        self.assertNotIn("noise", self.out.getvalue())
        self.assertFalse(self.runner.run(self.python("print('the reason'); raise SystemExit(3)")))
        self.assertIn("the reason", self.out.getvalue())
        self.assertEqual((["step"], ["step"]), (self.runner.passed, self.runner.failed))

    def test_generate(self) -> None:
        self.commit({"committed": "old", ".gitignore": "ignored\n"})
        (self.root / "uncommitted").write_text("new")
        write = "from pathlib import Path; Path({!r}).write_text({!r})".format
        cases = [
            ("コミットしていない生成物が最新", write("uncommitted", "new"), [], ""),
            ("git が無視するファイル", write("ignored", "new"), [], ""),
            ("古い生成物", write("committed", "new"), ["generated"], "committed"),
            ("足りない生成物", write("added", "new"), ["generated"], "added"),
            ("生成の失敗", "raise SystemExit(1)", ["step"], ""),
        ]
        for name, code, failed, reported in cases:
            with self.subTest(name):
                self.runner.failed.clear()
                self.runner.generate("generated", [self.python(code)])
                self.assertEqual(failed, self.runner.failed)
                self.assertIn(reported, self.out.getvalue())
        self.assertEqual("", self.git("diff", "--cached", "--name-only"), "the index is not changed")


class MainTest(RepositoryTestCase):
    """関わる検査だけを流すことを、振り分け (scripts/ci-changes.sh) は本物を使って確認する。"""

    def setUp(self) -> None:
        super().setUp()
        script = Path(check_local.__file__).with_name("ci-changes.sh")
        self.commit({"scripts/ci-changes.sh": script.read_text(encoding="utf-8")})
        (self.root / "scripts/ci-changes.sh").chmod(0o755)
        self.git("commit", "-qam", "mode")
        self.git("switch", "-qc", "topic")

    def run_main(
        self, *args: str, fail: str = "", packages: object = PACKAGES, regenerated: dict[str, dict[str, str]] | None = None,
    ) -> tuple[int, list[str], str]:
        """流した検査の名前を返す。検査のコマンドは流さず、名前が fail のものだけを失敗にする。

        regenerated は、検査の名前ごとの、その検査が作り直したことにするファイル。
        """
        ran: list[str] = []

        def run(runner: Runner, step: Step) -> bool:
            ran.append(step.name)
            for path, text in (regenerated or {}).get(step.name, {}).items():
                (self.root / path).parent.mkdir(parents=True, exist_ok=True)
                (self.root / path).write_text(text)
            runner.report(step.name, step.name != fail, "", 0)
            return step.name != fail

        out = io.StringIO()
        with (
            mock.patch.object(Runner, "run", run),
            mock.patch.object(check_local, "go_packages", side_effect=[packages] * 2),
            contextlib.redirect_stdout(out),
        ):
            code = check_local.main(["--base", "main", *args], self.root)
        return code, sorted(ran), out.getvalue()

    BACKEND = ["backend: format", "backend: generate", "backend: go mod tidy", "backend: lint", "backend: test"]
    FRONTEND = ["frontend: build", "frontend: demo", "frontend: lint", "frontend: relay", "frontend: test"]

    def test_related_checks(self) -> None:
        cases = [
            ("文書だけ", "docs/a.md", [], ["rules"]),
            ("Go だけ", "backend/domain/a.go", [], [*self.BACKEND, "rules"]),
            ("画面だけ", "frontend/src/a.tsx", [], [*self.FRONTEND, "rules"]),
            ("関わらないプロジェクト", "backend/domain/a.go", ["frontend"], []),
            ("プロジェクトの指定", "backend/domain/a.go", ["backend"], self.BACKEND),
            ("すべて", "docs/a.md", ["--all"], [*self.BACKEND, *self.FRONTEND, "rules"]),
        ]
        for name, path, args, want in cases:
            with self.subTest(name):
                self.git("reset", "-q", "--hard", "main")
                self.commit({path: "changed"})
                code, ran, _ = self.run_main(*args)
                self.assertEqual((0, want), (code, ran))

    def test_packages_to_test(self) -> None:
        cases = [
            ("変えたパッケージ", "backend/web/a.go", PACKAGES, "1 package(s)"),
            ("どのパッケージに関わるか分からないファイル", "backend/go.mod", PACKAGES, "all the packages"),
            ("パッケージの一覧を読めない", "backend/go.mod", subprocess.CalledProcessError(1, "go"), "all the packages"),
        ]
        for name, path, packages, want in cases:
            with self.subTest(name):
                self.git("reset", "-q", "--hard", "main")
                self.commit({path: "changed"})
                code, ran, out = self.run_main(packages=packages)
                self.assertEqual((0, [*self.BACKEND, "rules"]), (code, ran))
                self.assertIn(f"backend: test runs {want}\n", out)

    def test_checks_related_to_regenerated_files(self) -> None:
        self.commit({"backend/web/schema/a.graphqls": "changed"})
        _, ran, out = self.run_main(regenerated={
            "backend: generate": {"backend/web/generated.go": "new", "frontend/schema.graphql": "new"},
        })
        self.assertEqual([*self.BACKEND, *self.FRONTEND, "rules"], ran)
        self.assertIn("backend: test runs 1 package(s)\n", out)
        self.assertTrue(out.endswith("- backend: generated files\n"), out)

    def test_stale_route_tree(self) -> None:
        self.commit({"frontend/src/a.tsx": "changed"})
        _, _, out = self.run_main(regenerated={"frontend: build": {"frontend/src/routeTree.gen.ts": "new"}})
        self.assertTrue(out.endswith("- frontend: generated files\n"), out)

    def test_failure_does_not_stop_the_rest(self) -> None:
        self.commit({"backend/domain/a.go": "changed"})
        code, ran, out = self.run_main(fail="backend: lint")
        self.assertEqual((1, [*self.BACKEND, "rules"]), (code, ran))
        self.assertTrue(out.endswith("1 failed\n- backend: lint\n"), out)

    def test_wrong_arguments(self) -> None:
        for args in (["unknown"], ["--base", "missing"], ["--jobs", "0"]):
            with self.subTest(args), contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit) as e:
                self.run_main(*args)
            self.assertEqual(2, e.exception.code)
