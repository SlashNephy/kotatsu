from checks.manual_memo import CHECK
from checklib.testing import RepositoryTestCase


class ManualMemoTest(RepositoryTestCase):
    def test_findings(self) -> None:
        old = "  const a = useMemo(() => 1, []);\n"
        for name, path, before, after, want in [
            ("added", "frontend/src/a.tsx", "", "x\nconst a = useMemo(() => 1, []);\n", [2]),
            ("useCallback", "frontend/src/a.ts", "", "const f = useCallback(() => {}, []);\n", [1]),
            ("namespace and type arguments", "frontend/src/a.ts", "", "const a = React.useMemo<\n  A\n>(f, []);\n", [1]),
            ("rewritten", "frontend/src/a.ts", old, "  const b = useMemo(() => 2, []);\n", []),
            ("another hook in the same hunk", "frontend/src/a.ts", old, "const f = useCallback(g, []);\n", [1]),
            ("one of two is new", "frontend/src/a.ts", old, old + "const b = useMemo(() => 2, []);\n", [2]),
            ("import", "frontend/src/a.ts", "", "import { useMemo } from 'react';\n", []),
            ("comment", "frontend/src/a.ts", "", "// useMemo(x) は使わない\n * useCallback(x)\nf(); // useMemo(x)\nf(); //useMemo(x)\n{/* useMemo(x) */}\n", []),
            ("URL before the call", "frontend/src/a.ts", "", "f('https://a.jp', useMemo(g, []));\n", [1]),
            ("similar name", "frontend/src/a.ts", "", "useMemoized(x);\nreuseMemo(x);\n", []),
            ("generated", "frontend/src/__generated__/a.ts", "", "useMemo(x);\n", []),
            ("outside of the frontend", "docs/a.ts", "", "useMemo(x);\n", []),
        ]:
            with self.subTest(name):
                context = self.change({path: before}, {path: after})
                self.assertEqual([(path, n) for n in want], [(f.path, f.line) for f in CHECK.run(context)])

    def test_moved_to_another_file(self) -> None:
        call = "const a = useMemo(() => 1, []);\n"
        context = self.change(
            {"frontend/a.ts": f"1\n{call}2\n", "frontend/b.ts": "1\n"},
            {"frontend/a.ts": "1\n2\n", "frontend/b.ts": f"1\n{call}{call}"},
        )
        # 消したのは 1 つなので、移した先に 2 つあれば 1 つは新しい
        self.assertEqual(["frontend/b.ts"], [f.path for f in CHECK.run(context)])
