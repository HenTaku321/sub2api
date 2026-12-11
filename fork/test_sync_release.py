import contextlib
import os
from pathlib import Path
import tempfile
import unittest
from sync_release import VERSION, git, prepare_merge, release_tag


class ReleaseSyncTests(unittest.TestCase):
    def test_stable_releases_only(self):
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 0), "v0.2.28")
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 1), "v0.2.28-codexheaders.1")
        for release in [{"tag_name": "v0.2.28-rc1"}, {"tag_name": "main"},
                        {"tag_name": "v0.2.28", "prerelease": True},
                        {"tag_name": "v0.2.28", "draft": True}]:
            with self.assertRaises(ValueError):
                release_tag(release, 0)

    def test_fork_release_without_upstream_change(self):
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 0, "0.2.29"), "v0.2.29")
        self.assertEqual(release_tag({"tag_name": "v0.2.28"}, 0, "0.2.28.1"), "v0.2.28.1")

    def test_upstream_merge_keeps_versions_increasing(self):
        cases = [
            ("v0.2.29", "0.2.28.1", "v0.2.29"),
            ("v0.2.29", "0.2.28.9", "v0.2.29"),
            ("v0.2.29", "0.2.29", "v0.2.30"),
            ("v0.2.29", "0.2.30", "v0.2.31"),
            ("v0.2.31", "0.2.29", "v0.2.31"),
            ("v0.3.0", "0.2.29", "v0.3.0"),
            ("v0.2.9", "0.2.10", "v0.2.11"),
            ("v0.2.28", "0.2.28.1", "v0.2.28.2"),
        ]
        for upstream, current, expected in cases:
            with self.subTest(upstream=upstream, current=current):
                self.assertEqual(release_tag({"tag_name": upstream}, 0, current, True), expected)

    def test_invalid_fork_version_rejected(self):
        for version in ["main", "v0.2.29", "0.2.29-rc1", "0.2"]:
            with self.subTest(version=version), self.assertRaises(ValueError):
                release_tag({"tag_name": "v0.2.28"}, 0, version)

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
                VERSION.parent.mkdir(parents=True)
                VERSION.write_text("0.2.28\n")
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

    def test_version_conflict_uses_planned_fork_version(self):
        with self.repository() as base:
            git("checkout", "-b", "upstream")
            VERSION.write_text("0.2.29\n")
            Path("new-feature").write_text("upstream\n")
            git("add", "."); git("commit", "-m", "release")
            target = git("rev-parse", "HEAD").stdout.strip()
            git("checkout", "-b", "stable", base)
            VERSION.write_text("0.2.30\n")
            Path("header").write_text("patched\n")
            git("commit", "-am", "fork release")
            self.assertTrue(prepare_merge(base, target, "v0.2.29", "0.2.31"))
            self.assertEqual(VERSION.read_text(), "0.2.31\n")
            self.assertEqual(Path("header").read_text(), "patched\n")
            self.assertTrue(Path("new-feature").exists())
            self.assertEqual(git("status", "--porcelain").stdout, "")
            self.assertFalse(prepare_merge(target, target, "v0.2.29", "0.2.31"))

    def test_non_version_conflict_still_aborts(self):
        with self.repository() as base:
            git("checkout", "-b", "upstream")
            VERSION.write_text("0.2.29\n")
            Path("header").write_text("upstream change\n")
            git("commit", "-am", "release")
            target = git("rev-parse", "HEAD").stdout.strip()
            git("checkout", "-b", "stable", base)
            VERSION.write_text("0.2.30\n")
            Path("header").write_text("our patch\n")
            git("commit", "-am", "fork release")
            before = git("rev-parse", "HEAD").stdout
            with self.assertRaisesRegex(RuntimeError, "merge failed"):
                prepare_merge(base, target, "v0.2.29", "0.2.31")
            self.assertEqual(git("rev-parse", "HEAD").stdout, before)
            self.assertEqual(git("status", "--porcelain").stdout, "")
            self.assertEqual(VERSION.read_text(), "0.2.30\n")

    def test_rewind_rejected(self):
        with self.repository() as base:
            Path("header").write_text("next\n")
            git("commit", "-am", "next")
            current = git("rev-parse", "HEAD").stdout.strip()
            with self.assertRaisesRegex(RuntimeError, "rewinds"):
                prepare_merge(current, base, "v0.1.0")


if __name__ == "__main__":
    unittest.main()
