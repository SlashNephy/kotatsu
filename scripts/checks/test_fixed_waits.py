from checks.fixed_waits import CHECK
from checklib.testing import RepositoryTestCase

GO = "backend/internal/a_test.go"
TS = "frontend/src/a.test.tsx"
SLEEP = "\ttime.Sleep(time.Second)\n"


class FixedWaitsTest(RepositoryTestCase):
    def test_findings(self) -> None:
        for name, path, before, after, want in [
            ("Go", GO, "", f"x\n{SLEEP}", [2]),
            ("Go in the product", "backend/internal/a.go", "", SLEEP, []),
            ("Go in a comment", GO, "", "// time.Sleep(1) は使わない\nf() // time.Sleep(1)\n", []),
            ("Go already there", GO, SLEEP, f"x\n{SLEEP}", []),
            ("Go one more", GO, SLEEP, SLEEP + SLEEP, [2]),
            ("Go with another duration", GO, SLEEP, "\ttime.Sleep(time.Minute)\n", [1]),
            ("Vitest", TS, "", "await new Promise((resolve) => setTimeout(resolve, 600));\n", [1]),
            ("Vitest with a variable", TS, "", "new Promise((done) => setTimeout(done, ms));\n", [1]),
            ("Vitest until the next task", TS, "", "new Promise((resolve) => setTimeout(resolve, 0));\n", []),
            ("callback", TS, "", "setTimeout(() => controller.abort(), 100);\n", []),
            ("screen", "frontend/src/a.tsx", "", "setTimeout(resolve, 600);\n", []),
            ("Playwright", "frontend/e2e/stack/a.spec.ts", "", "await page.waitForTimeout(300);\n", [1]),
            ("Playwright helper", "frontend/e2e/stack/setup.ts", "", "await page.waitForTimeout(300);\n", [1]),
        ]:
            with self.subTest(name):
                context = self.change({path: before}, {path: after})
                self.assertEqual([(path, n) for n in want], [(f.path, f.line) for f in CHECK.run(context)])

    def test_moved_to_another_file(self) -> None:
        other = "backend/internal/b_test.go"
        context = self.change({GO: f"1\n{SLEEP}", other: "1\n"}, {GO: "1\n", other: f"1\n{SLEEP}{SLEEP}"})
        # 消したのは 1 つなので、移した先に 2 つあれば 1 つは新しい
        self.assertEqual([other], [f.path for f in CHECK.run(context)])
