#!/bin/sh
# docs-fix.sh: publish the docs of the last release again, from the commit that
# is checked out. For a typo, or anything else that shouldn't wait for a release.
#
# It tags the commit docs-vX.Y.Z-N and pushes the tag, which starts
# .github/workflows/pages.yml. First it builds the whole site, which fails if
# the app has changed since vX.Y.Z: the docs would be ahead of the download. Then
# put the fix on a branch from the release's newest docs- tag, or from vX.Y.Z if
# it has none, and run this there.
set -eu
cd "$(dirname "$0")/.."
[ -z "$(git status --porcelain)" ] || { echo "docs-fix: commit your changes first" >&2; exit 1; }
git fetch -q --tags origin
release=$(git tag --merged HEAD --list 'v*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -1)
[ -n "$release" ] || { echo "docs-fix: no release here to fix" >&2; exit 1; }
last=$(git tag --list "docs-$release-*" | sed 's/.*-//' | sort -n | tail -1)
# Only the newest is published, so it has to have the ones before in it.
if [ -n "$last" ] && ! git merge-base --is-ancestor "docs-$release-$last" HEAD; then
  echo "docs-fix: docs-$release-$last isn't in this commit, so publishing it would undo that fix. Merge that tag first, or start from it" >&2; exit 1
fi
tag=docs-$release-$((${last:-0} + 1))
git tag -a "$tag" -m "Docs of $release"
if ! (cd docs-site && go run . -all -tag "$tag" -out _site); then
  git tag -d "$tag" >/dev/null
  echo "docs-fix: nothing was published" >&2; exit 1
fi
git push -q origin "refs/tags/$tag" || { git tag -d "$tag" >/dev/null; exit 1; }
echo "pushed $tag: the docs of $release go live when its pages run has finished"
