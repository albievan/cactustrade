#!/usr/bin/env bash
# Prints cactusTrade's build number: the number of commits on HEAD, so every new commit (every
# new version) gets a higher one. A build from a tree with uncommitted changes is not that
# commit, so it gets the next number with "-local" (e.g. 116-local after build 115); the commit
# that follows takes the plain number. Outside git: 0. Usage: build-number.sh [dir]
set -euo pipefail
dir="${1:-.}"
count="$(git -C "$dir" rev-list --count HEAD 2>/dev/null)" || { echo 0; exit 0; }
if [[ -n "$(git -C "$dir" status --porcelain 2>/dev/null)" ]]; then
  echo "$((count + 1))-local"
else
  echo "$count"
fi
