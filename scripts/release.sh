#!/usr/bin/env bash
# Releases a new version: bumps addon/config.yaml, commits, tags, builds and
# pushes the image, then pushes main and the tag to GitHub.
#
# Usage: scripts/release.sh 1.2.1         (make release VERSION=1.2.1 is the same)
#
# Nothing reaches GitHub unless the image was pushed. If a step fails, fix the
# cause and run the same command again: a version already committed and tagged
# at HEAD is not bumped twice.
#
# SKIP_IMAGE=1 skips the image (e.g. when off the LAN).
# Needs git and docker, not make. Works on Linux and macOS.
set -euo pipefail
cd "$(dirname "$0")/.."

die() { echo "release: $*" >&2; exit 1; }

version="${1:-}"
version="${version#v}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: scripts/release.sh x.y.z"
tag="v$version"

[ "$(git symbolic-ref --short -q HEAD)" = main ] || die "not on main"
git diff --quiet && git diff --cached --quiet ||
  die "working tree has uncommitted changes, commit or stash them first"
git fetch -q origin main
git merge-base --is-ancestor origin/main HEAD || die "main is behind origin/main, pull first"
[ -z "$(git ls-remote --tags origin "refs/tags/$tag")" ] || die "$tag is already on GitHub"

if tagged=$(git rev-parse -q --verify "refs/tags/$tag^{commit}"); then
  [ "$tagged" = "$(git rev-parse HEAD)" ] || die "$tag exists on another commit"
  echo "release: $tag is already committed and tagged, continuing" >&2
else
  # Not sed -i: GNU and BSD sed take its argument differently.
  tmp=$(mktemp)
  trap 'rm -f "$tmp"' EXIT
  sed "s/^version: \"[^\"]*\"/version: \"$version\"/" addon/config.yaml > "$tmp"
  grep -q "^version: \"$version\"" "$tmp" || die "no version line found in addon/config.yaml"
  cat "$tmp" > addon/config.yaml
  git add addon/config.yaml
  # Nothing to commit if the version was bumped earlier without a tag.
  git diff --cached --quiet || git commit -q -m "chore: bump version to $version"
  git tag -a "$tag" -m "$tag"
fi

[ -n "${SKIP_IMAGE:-}" ] || scripts/docker-push.sh "$tag"

# One push, so GitHub never has the version without its tag. The pre-push hook
# would build the image again.
SKIP_DOCKER_PUSH=1 git push --atomic origin main "refs/tags/$tag"
echo "release: $tag released" >&2
