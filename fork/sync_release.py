#!/usr/bin/env python3
"""Prepare a release merge locally. Publishing is a separate, post-validation step."""
import json
import os
from pathlib import Path
import re
import subprocess

UPSTREAM = "Wei-Shaw/sub2api"
STATE = Path("fork/upstream.json")


def run(*args, check=True):
    return subprocess.run(args, check=check, text=True, capture_output=True)


def git(*args, check=True):
    return run("git", *args, check=check)


def release_tag(release, revision):
    tag = release["tag_name"]
    if release.get("draft") or release.get("prerelease") or not re.fullmatch(r"v\d+\.\d+\.\d+", tag):
        raise ValueError("Only upstream stable vMAJOR.MINOR.PATCH releases are accepted")
    if not isinstance(revision, int) or isinstance(revision, bool) or revision < 0:
        raise ValueError("patch_revision must be a non-negative integer")
    return tag if revision == 0 else f"{tag}-codexheaders.{revision}"


def prepare_merge(old_commit, target_commit, tag):
    """Reject release rewinds and stop cleanly on conflicts, without pushing."""
    if git("status", "--porcelain").stdout.strip():
        raise RuntimeError("Working tree must be clean before synchronizing")
    if git("merge-base", "--is-ancestor", old_commit, "HEAD", check=False).returncode:
        raise RuntimeError("Recorded upstream commit is absent from the fork history")
    if git("merge-base", "--is-ancestor", old_commit, target_commit, check=False).returncode:
        raise RuntimeError("Upstream release rewinds/diverges from the recorded release")
    if old_commit == target_commit:
        return False
    merged = git("merge", "--no-ff", "--no-commit", target_commit, check=False)
    if merged.returncode:
        conflicts = git("diff", "--name-only", "--diff-filter=U").stdout.strip()
        git("merge", "--abort", check=False)
        raise RuntimeError(f"Upstream merge failed; stable was not pushed. Conflicts: {conflicts}\n{merged.stderr}")
    STATE.write_text(json.dumps({"tag": tag, "commit": target_commit}, indent=2) + "\n")
    git("add", str(STATE))
    git("commit", "-m", f"Merge upstream release {tag}")
    return True


def main():
    config = json.loads(Path("fork/config.json").read_text())
    previous = json.loads(STATE.read_text())
    release = json.loads(run("gh", "api", f"repos/{UPSTREAM}/releases/latest").stdout)
    tag = release_tag(release, config["patch_revision"])
    upstream_tag = release["tag_name"]
    git("fetch", "--no-tags", "https://github.com/" + UPSTREAM + ".git",
        f"refs/tags/{upstream_tag}:refs/remotes/upstream/release-candidate")
    target = git("rev-parse", "refs/remotes/upstream/release-candidate^{commit}").stdout.strip()
    if previous["tag"] == upstream_tag and previous["commit"] != target:
        raise RuntimeError("Previously recorded upstream tag moved; manual review required")
    prepare_merge(previous["commit"], target, upstream_tag)
    repository = os.environ["GITHUB_REPOSITORY"]
    existing = run("gh", "api", f"repos/{repository}/releases/tags/{tag}", check=False)
    if existing.returncode and "HTTP 404" not in existing.stderr:
        raise RuntimeError(existing.stderr)
    published = existing.returncode == 0 and not json.loads(existing.stdout)["draft"]
    outputs = {"build": str(not published).lower(), "tag": tag, "version": tag[1:],
               "upstream_tag": upstream_tag, "sha": git("rev-parse", "HEAD").stdout.strip()}
    with open(os.environ["GITHUB_OUTPUT"], "a") as output:
        for key, value in outputs.items():
            output.write(f"{key}={value}\n")
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
        summary.write(f"Upstream: {upstream_tag} ({target})\n\nFork release: {tag}\n\nBuild: {not published}\n")
    print(json.dumps(outputs))


if __name__ == "__main__":
    main()
