#!/bin/sh
# Prints the next release tag for HEAD of the current git repository (KIN-127), used by .github/workflows/release.yml.
#   next-version.sh [auto|patch|minor|major]   (default auto)
# The base is the highest stable tag vX.Y.Z reachable from HEAD (pre-release tags are ignored); none -> v0.1.0.
# auto: markers in the titles of the commits since the base — a commit's subject line, or for a merge commit also
#       the first line of its body (GitHub puts the pull request title there): "[major]" -> major, else "[minor]"
#       -> minor, else patch. A "BREAKING CHANGE:" footer line in any commit message also means major.
# Prints nothing (exit 0) when HEAD already carries a stable tag: there is nothing new to release.
set -eu
bump=${1:-auto}
case $bump in auto | patch | minor | major) ;; *)
  echo "next-version.sh: unknown bump '$bump' (auto, patch, minor or major)" >&2
  exit 2
  ;;
esac

stable='^v[0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*$'
if git tag --points-at HEAD | grep -q "$stable"; then
  echo "next-version.sh: HEAD is already tagged $(git tag --points-at HEAD | grep "$stable" | head -n1)" >&2
  exit 0
fi

base=$(git tag --merged HEAD | grep "$stable" | sort -V | tail -n1 || true)
if [ -z "$base" ]; then
  echo v0.1.0
  exit 0
fi

if [ "$bump" = auto ]; then
  titles=$({
    git log --format=%s "$base..HEAD"
    git log --merges --format='MERGE-TITLE %b' "$base..HEAD" | sed -n 's/^MERGE-TITLE //p'
  })
  if printf '%s\n' "$titles" | grep -Fq '[major]' || git log --format=%B "$base..HEAD" | grep -q '^BREAKING CHANGE:'; then
    bump='major'
  elif printf '%s\n' "$titles" | grep -Fq '[minor]'; then
    bump='minor'
  else
    bump='patch'
  fi
fi

v=${base#v}
major=${v%%.*}
rest=${v#*.}
minor=${rest%%.*}
patch=${rest#*.}
case $bump in
  major) echo "v$((major + 1)).0.0" ;;
  minor) echo "v$major.$((minor + 1)).0" ;;
  patch) echo "v$major.$minor.$((patch + 1))" ;;
esac
