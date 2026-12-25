from checks.mantine_test_env import CHECK
from checklib import Context
from checklib.testing import RepositoryTestCase


class MantineTestEnvTest(RepositoryTestCase):
    def found(self) -> list[tuple[str, int | None]]:
        return [(f.path, f.line) for f in CHECK.run(Context(self.root))]

    def test_findings(self) -> None:
        self.commit(
            {
                "frontend/src/a.test.tsx": '<MantineProvider env="test">\n<MantineProvider\n  theme={theme}\n  env="test"\n>\n',
                "frontend/src/arrow.test.tsx": '<MantineProvider getRootElement={() => { return root }} env={"test"}>\n',
                # テストではない画面のコードは対象にしない
                "frontend/src/main.tsx": "<MantineProvider theme={theme}>\n",
            }
        )
        self.assertEqual([], self.found())
        self.commit(
            {
                "frontend/src/b.test.tsx": "\n<MantineProvider>\n<MantineProvider\n  theme={theme}\n>\n",
                "frontend/src/test/route.tsx": '<MantineProvider theme={theme} data-env="test">\n',
            }
        )
        self.assertEqual(
            [("frontend/src/b.test.tsx", 2), ("frontend/src/b.test.tsx", 3), ("frontend/src/test/route.tsx", 1)],
            self.found(),
        )
