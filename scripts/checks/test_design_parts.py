from checks.design_parts import CHECK
from checklib import Context
from checklib.testing import RepositoryTestCase


class DesignPartsTest(RepositoryTestCase):
    def findings(self, files: dict[str, str]) -> list[tuple[str, int]]:
        self.commit(files)
        return [(f.path, f.line) for f in CHECK.run(Context(self.root))]

    def check(self, cases: dict[str, bool], path: str = "frontend/src/a.tsx") -> None:
        for line, found in cases.items():
            with self.subTest(line):
                self.assertEqual([(path, 2)] if found else [], self.findings({path: f"\n{line}\n"}))

    def test_titles(self) -> None:
        self.check(
            {
                "<Title order={2}>録画</Title>": True,
                "<Title\n  order={2}\n>": True,
                "<TitleMenu />": False,
                "<PageTitle>録画</PageTitle>": False,
            }
        )
        self.check({"<Title order={3} />": False}, "frontend/src/futon/CardTitle.tsx")
        self.check({"<Title order={1} />": False}, "frontend/src/routes/__root.tsx")

    def test_weight(self) -> None:
        self.check(
            {
                "<Text fw={500} />": True,
                '<Text fw="600" />': True,
                "<Text fw={marked ? 700 : 500} />": True,
                "<Text fw={700} />": False,
                "<Text fw={marked ? 700 : undefined} />": False,
            }
        )
        self.check({"<Badge fw={500} />": False}, "frontend/src/futon/ProgramMarks.tsx")

    def test_spacing(self) -> None:
        self.check(
            {
                "<Stack gap={8} />": True,
                "<Stack mt={-4} />": True,
                "<Stack gap={{ base: 4, sm: 10 }} />": True,
                "<Stack p={wide ? 'md' : 3} />": True,
                "<Stack gap={0} mt={2} pt={4} px={6} />": False,
                "<Stack gap=\"xs\" p={wide ? 'md' : 4} />": False,
                "<Stack gap={rows > 8 ? 4 : 0} />": False,
                "<Stack w={8} size={18} />": False,
            }
        )

    def test_buttons(self) -> None:
        self.check(
            {
                '<Button variant="outline" />': True,
                "<Button variant={on ? 'light' : 'outline'} />": True,
                '<Button variant="white" />': True,
                "<Button variant={count < 0 ? 'outline' : 'default'} />": True,
                '<Button aria-label="a > b" variant="outline" />': True,
                "<Button variant={kind === 'outline' ? 'light' : 'default'} />": False,
                '<Button variant="subtle" />': False,
                "<Button />": False,
                '<Badge variant="outline" />': False,
                '<Button leftSection={<Badge variant="outline" />} variant="light" />': False,
            }
        )
        self.check({'<Button variant="white" />': False}, "frontend/src/yunomi/PlayerControls.tsx")

    def test_the_line_of_a_multiline_tag(self) -> None:
        path = "frontend/src/a.tsx"
        text = "<Button\n  onClick={() => run()}\n  variant=\"outline\"\n>"
        self.assertEqual([(path, 3)], self.findings({path: text}))

    def test_tests_and_stories_are_ignored(self) -> None:
        line = "<Stack gap={8} />"
        self.assertEqual([], self.findings({"frontend/src/a.test.tsx": line, "frontend/src/a.stories.tsx": line}))
