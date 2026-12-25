from checks.one_migration import CHECK
from checklib.testing import RepositoryTestCase

DIR = "backend/db/migrations"


class OneMigrationTest(RepositoryTestCase):
    def test_findings(self) -> None:
        sql = "CREATE TABLE a (id bigint);\n" * 5
        old: dict[str, str | None] = {f"{DIR}/1_old.sql": sql, f"{DIR}/atlas.sum": "x\n"}
        for name, after, want in [
            ("none", {"a.txt": "a\n"}, []),
            ("one", {f"{DIR}/2_a.sql": "A\n", f"{DIR}/atlas.sum": "y\n"}, []),
            ("two", {f"{DIR}/2_a.sql": "A\n", f"{DIR}/3_b.sql": "B\n"}, [f"{DIR}/3_b.sql"]),
            ("three", {f"{DIR}/2_a.sql": "A\n", f"{DIR}/3_b.sql": "B\n", f"{DIR}/4_c.sql": "C\n"},
             [f"{DIR}/3_b.sql", f"{DIR}/4_c.sql"]),
            ("renamed and added", {f"{DIR}/1_old.sql": None, f"{DIR}/5_old.sql": sql, f"{DIR}/6_a.sql": "A\n"}, []),
            ("edited and added", {f"{DIR}/1_old.sql": sql + "-- x\n", f"{DIR}/2_a.sql": "A\n"}, []),
            ("other directory", {"backend/a.sql": "A\n", "backend/b.sql": "B\n"}, []),
        ]:
            with self.subTest(name):
                self.git("rm", "-rq", "--ignore-unmatch", "backend")
                self.assertEqual(want, [f.path for f in CHECK.run(self.change(old, after))])
