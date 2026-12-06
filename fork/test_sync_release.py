import contextlib
import os
from pathlib import Path
import tempfile
import unittest
from sync_release import git, prepare_merge, release_tag


class ReleaseSyncTests(unittest.TestCase):
    def test_stable_releases_only(self):
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 0), "v0.2.28")
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 1), "v0.2.28-codexheaders.1")
        for release in [{"tag_name": "v0.2.28-rc1"}, {"tag_name": "main"},
                        {"tag_name": "v0.2.28", "prerelease": True},
                        {"tag_name": "v0.2.28", "draft": True}]:
            with self.assertRaises(ValueError):
                release_tag(release, 0)

    @contextlib.contextmanager
    def repository(self):
        old_cwd = Path.cwd()
        with tempfile.TemporaryDirectory() as directory:
            try:
                os.chdir(directory)
                git("init", "-b", "main")
                git("config", "user.name", "Test")
                git("config", "user.email", "test@example.invalid")
                Path("fork").mkdir()
                Path("fork/upstream.json").write_text("{}\n")
                Path("header").write_text("original\n")
                git("add", ".")
                git("commit", "-m", "base")
                yield git("rev-parse", "HEAD").stdout.strip()
            finally:
                os.chdir(old_cwd)

    def test_clean_merge_retains_patch(self):
        with self.repository() as base:
            git("checkout", "-b", "upstream")
            Path("new-feature").write_text("upstream\n")
            git("add", "."); git("commit", "-m", "release")
            target = git("rev-parse", "HEAD").stdout.strip()
            git("checkout", "-b", "stable", base)
            Path("header").write_text("patched\n")
            git("commit", "-am", "patch")
            self.assertTrue(prepare_merge(base, target, "v0.2.28"))
            self.assertEqual(Path("header").read_text(), "patched\n")
            self.assertTrue(Path("new-feature").exists())
            self.assertEqual(git("status", "--porcelain").stdout, "")
            self.assertFalse(prepare_merge(target, target, "v0.2.28"))

    def test_conflict_leaves_branch_unchanged(self):
        with self.repository() as base:
            git("checkout", "-b", "upstream")
            Path("header").write_text("upstream change\n")
            git("commit", "-am", "release")
            target = git("rev-parse", "HEAD").stdout.strip()
            git("checkout", "-b", "stable", base)
            Path("header").write_text("our patch\n")
            git("commit", "-am", "patch")
            before = git("rev-parse", "HEAD").stdout
            with self.assertRaisesRegex(RuntimeError, "merge failed"):
                prepare_merge(base, target, "v0.2.28")
            self.assertEqual(git("rev-parse", "HEAD").stdout, before)
            self.assertEqual(git("status", "--porcelain").stdout, "")
            self.assertEqual(Path("header").read_text(), "our patch\n")

    def test_rewind_rejected(self):
        with self.repository() as base:
            Path("header").write_text("next\n")
            git("commit", "-am", "next")
            current = git("rev-parse", "HEAD").stdout.strip()
            with self.assertRaisesRegex(RuntimeError, "rewinds"):
                prepare_merge(current, base, "v0.1.0")


if __name__ == "__main__":
    unittest.main()
