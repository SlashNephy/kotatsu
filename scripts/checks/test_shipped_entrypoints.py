from checks.shipped_entrypoints import CHECK, CONFIG
from checklib import Context
from checklib.testing import RepositoryTestCase

GORELEASER = "builds:\n  - id: kotatsu\n    dir: backend\n    main: ./cmd/kotatsu\n"


class ShippedEntrypointsTest(RepositoryTestCase):
    def paths(self) -> list[str]:
        return [f.path for f in CHECK.run(Context(self.root))]

    def test_findings(self) -> None:
        self.commit({CONFIG: GORELEASER, "backend/cmd/kotatsu/main.go": "", "backend/internal/cmd/fake/main.go": ""})
        self.assertEqual([], self.paths())
        self.commit({"backend/cmd/fake/a.go": "", "backend/cmd/fake/main.go": ""})
        self.assertEqual(["backend/cmd/fake/a.go"], self.paths())
        (self.root / "backend/cmd/fake/a.go").unlink()
        (self.root / "backend/cmd/fake/main.go").unlink()
        self.assertEqual([], self.paths())

    def test_missing_configuration(self) -> None:
        self.assertEqual([CONFIG], self.paths())
