from checks.design_colors import CHECK
from checklib import Context
from checklib.testing import RepositoryTestCase


class DesignColorsTest(RepositoryTestCase):
    def findings(self, files: dict[str, str]) -> list[tuple[str, int]]:
        self.commit(files)
        return [(f.path, f.line) for f in CHECK.run(Context(self.root))]

    def test_colors(self) -> None:
        path = "frontend/src/a.tsx"
        for line, found in {
            '<Badge color="green" />': True,
            '<Text c="blue.6" />': True,
            "<Badge color={ok ? 'green' : 'red'} />": True,
            "  color: var(--mantine-color-blue-6);": True,
            '<Badge color="teal" />': False,
            "{ key: Keys.blue, color: 'blue' }": False,
            '<Text c="dimmed">blue</Text>': False,
        }.items():
            with self.subTest(line):
                self.assertEqual([(path, 2)] if found else [], self.findings({path: f"\n{line}\n"}))

    def test_tests_and_stories_are_ignored(self) -> None:
        line = '<Badge color="green" />'
        self.assertEqual([], self.findings({"frontend/src/a.test.tsx": line, "frontend/src/a.stories.tsx": line}))
