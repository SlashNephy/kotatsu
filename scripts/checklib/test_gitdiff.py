from checklib.testing import RepositoryTestCase


class ReadDiffTest(RepositoryTestCase):
    def test_line_numbers(self) -> None:
        diff = self.change({"a.txt": "1\n2\n3\n"}, {"a.txt": "1\ntwo\n3\n4\n"}).diff
        first, second = diff.hunks["a.txt"]
        self.assertEqual(([(2, "2")], [(2, "two")]), first)
        self.assertEqual(([], [(4, "4")]), second)

    def test_content_that_looks_like_a_header(self) -> None:
        diff = self.change({"a.txt": "x\n-- a/old\n"}, {"a.txt": "x\n++ b/other\n"}).diff
        self.assertEqual({"a.txt"}, set(diff.hunks))
        self.assertEqual([(2, "++ b/other")], diff.hunks["a.txt"][0].added)

    def test_added_renamed_and_deleted_files(self) -> None:
        body = "".join(f"line {i}\n" for i in range(20))
        diff = self.change(
            {"old.txt": body, "gone.txt": "short\n"},
            {"old.txt": None, "日本 語.txt": body, "gone.txt": None, "new.txt": "", "b.txt": "b\n"},
        ).diff
        self.assertEqual({"old.txt": "日本 語.txt"}, diff.renames)
        self.assertEqual({"new.txt", "b.txt"}, set(diff.added_files))
        self.assertEqual({"old.txt", "日本 語.txt", "gone.txt", "new.txt", "b.txt"}, diff.changed_files)
        self.assertEqual({"gone.txt", "b.txt"}, set(diff.hunks))

    def test_uncommitted_changes_are_ignored(self) -> None:
        context = self.change({"a.txt": "1\n"}, {})
        (self.root / "a.txt").write_text("2\n", encoding="utf-8")
        self.assertEqual({}, context.diff.hunks)
