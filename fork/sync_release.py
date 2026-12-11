#!/usr/bin/env python3
"""Prepare a release merge locally. Publishing is a separate, post-validation step."""
import json
import os
from pathlib import Path
import re
import subprocess

UPSTREAM = "Wei-Shaw/sub2api"
STATE = Path("fork/upstream.json")
VERSION = Path("backend/cmd/server/VERSION")


def run(*args, check=True):
    return subprocess.run(args, check=check, text=True, capture_output=True)


def git(*args, check=True):
    return run("git", *args, check=check)


def release_tag(release, revision, current_version=None, upstream_changed=False):
    tag = release["tag_name"]
    if release.get("draft") or release.get("prerelease") or not re.fullmatch(r"v\d+\.\d+\.\d+", tag):
        raise ValueError("Only upstream stable vMAJOR.MINOR.PATCH releases are accepted")
    if not isinstance(revision, int) or isinstance(revision, bool) or revision < 0:
        raise ValueError("patch_revision must be a non-negative integer")
    if revision > 0:
        return f"{tag}-codexheaders.{revision}"
    if current_version is None:
        return tag
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:\.\d+)?", current_version):
        raise ValueError("Fork VERSION must be MAJOR.MINOR.PATCH or MAJOR.MINOR.PATCH.FORK")
    current_parts = tuple(map(int, current_version.split(".")))
    current = current_parts if len(current_parts) == 4 else (*current_parts, 0)
    upstream = (*map(int, tag[1:].split(".")), 0)
    if upstream_changed and current >= upstream:
        # A fork-only release may already use the next upstream version number.
        # Publish its new upstream merge under a fresh, increasing fork version.
        if len(current_parts) == 4:
            return f"v{current[0]}.{current[1]}.{current[2]}.{current[3] + 1}"
        return f"v{current[0]}.{current[1]}.{current[2] + 1}"
    return tag if upstream > current else f"v{current_version}"


def prepare_merge(old_commit, target_commit, tag, version=None):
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
        if version is None or conflicts.splitlines() != [str(VERSION)]:
            git("merge", "--abort", check=False)
            raise RuntimeError(f"Upstream merge failed; stable was not pushed. Conflicts: {conflicts}\n{merged.stderr}")
        # VERSION is generated release metadata. Other conflicts still abort.
    if version is not None:
        VERSION.write_text(version + "\n")
        git("add", str(VERSION))
    STATE.write_text(json.dumps({"tag": tag, "commit": target_commit}, indent=2) + "\n")
    git("add", str(STATE))
    git("commit", "-m", f"Merge upstream release {tag}")
    return True


def main():
    config = json.loads(Path("fork/config.json").read_text())
    previous = json.loads(STATE.read_text())
    release = json.loads(run("gh", "api", f"repos/{UPSTREAM}/releases/latest").stdout)
    release_tag(release, config["patch_revision"])  # Validate before fetching.
    upstream_tag = release["tag_name"]
    git("fetch", "--no-tags", "https://github.com/" + UPSTREAM + ".git",
        f"refs/tags/{upstream_tag}:refs/remotes/upstream/release-candidate")
    target = git("rev-parse", "refs/remotes/upstream/release-candidate^{commit}").stdout.strip()
    if previous["tag"] == upstream_tag and previous["commit"] != target:
        raise RuntimeError("Previously recorded upstream tag moved; manual review required")
    tag = release_tag(release, config["patch_revision"], VERSION.read_text().strip(),
                      previous["commit"] != target)
    prepare_merge(previous["commit"], target, upstream_tag, tag[1:])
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
