#!/usr/bin/env bash
set -euo pipefail
: "${RELEASE_TAG:?}" "${SOURCE_SHA:?}" "${GITHUB_REPOSITORY:?}"
# Non-force push rejects concurrent branch changes. Never overwrite user work.
git push origin HEAD:refs/heads/stable
if gh release view "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --json isDraft > "$RUNNER_TEMP/fork-release.json" 2>/dev/null; then
  python3 -c 'import json,sys; assert json.load(open(sys.argv[1]))["isDraft"], "Refusing to overwrite a published release"' "$RUNNER_TEMP/fork-release.json"
  actual=$(gh api "repos/$GITHUB_REPOSITORY/git/ref/tags/$RELEASE_TAG" --jq .object.sha)
  test "$actual" = "$SOURCE_SHA"
else
  gh release create "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --target "$SOURCE_SHA" \
    --title "$RELEASE_TAG" --notes-file fork-dist/notes.md --draft
fi
gh release upload "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" fork-dist/*.tar.gz fork-dist/checksums.txt --clobber
gh release edit "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --notes-file fork-dist/notes.md --draft=false --prerelease=false --latest
