#!/bin/sh
# cactusTrade release (R84): publish a release folder made by `make dist` as the GitHub release
# v<VERSION>: the six programs, SHA256SUMS and SHA256SUMS.sig. Running cactusTrades find it
# there (System → Upgrade, `cactustrade upgrade`), and so do setup.sh and setup.ps1. The
# owner runs it, after committing VERSION:
#
#   make dist && make release
#
# It refuses unless the folder verifies against the published release key
# (scripts/allowed_signers, the key built into the programs) and its programs are VERSION.
set -eu
cd "$(dirname "$0")/.."
dir="${1:-dist}"
fail() { echo "release-publish: $*" >&2; exit 1; }
version="$(tr -d '[:space:]' <VERSION)"
tag="v$version"
scripts/release-verify.sh "$dir" || fail "$dir does not verify against scripts/allowed_signers: nothing is published"
ext=""
[ "$(go env GOOS)" = windows ] && ext=".exe"
own="$dir/cactustrade-$(go env GOOS)-$(go env GOARCH)$ext"
"$own" version | grep -q "^$version (build " || fail "the programs in $dir are not version $version: run make dist"
git diff --quiet HEAD -- VERSION || fail "commit VERSION first"
command -v gh >/dev/null 2>&1 || fail "the GitHub CLI (gh) is needed"
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
	[ "$(git rev-parse "$tag^{commit}")" = "$(git rev-parse HEAD)" ] || fail "tag $tag is on another commit than HEAD"
else
	git tag -a "$tag" -m "cactusTrade $version"
fi
git push origin "refs/tags/$tag"
gh release create "$tag" --verify-tag --title "cactusTrade $version" --generate-notes \
	"$dir"/cactustrade-* "$dir/SHA256SUMS" "$dir/SHA256SUMS.sig"
echo "published $tag: running cactusTrades offer it under System → Upgrade"
