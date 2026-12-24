#!/bin/sh
# Tests docs/site/version_check.py (KIN-642): the site shows the latest release tag, falls back to mkdocs.yml without
# tags, and no page writes the version by hand. Uses a fake site folder; needs python3 only.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/content" "$tmp/overrides"

# py CODE ARG... runs CODE with version_check imported.
py() {
  code=$1; shift
  PYTHONDONTWRITEBYTECODE=1 python3 -c "import sys; from pathlib import Path; sys.path.insert(0, sys.argv.pop(1))
import version_check as v
$code" "$here/../docs/site" "$@"
}
fail() { echo "FAIL: $1" >&2; echo "$out" >&2; exit 1; }

# version WANT FALLBACK TAG...: the chosen version is WANT.
version() {
  want=$1; fallback=$2; shift 2
  out=$(py 'print(*v.site_version(sys.argv[2:], sys.argv[1]), sep="|")' "$fallback" "$@")
  [ "${out%%|*}" = "$want" ] || fail "want $want from fallback $fallback and tags: $*"
}
version 0.6.6 0.6.5 v0.6.5 v0.6.6                  # the tag wins over mkdocs.yml
version 0.6.10 0.6.5 v0.6.10 v0.6.9                # numbers, not strings
[ "${out#*|}" = "" ] || fail "no warning expected when a tag is found"
version 0.6.5 0.6.5                                # no tags
case $out in *"no release tags"*) ;; *) fail "expected a warning without tags" ;; esac
version 0.6.5 0.6.5 v1 vnext v0.7.0-rc1 v2.0.0.1   # nothing that is not a stable release
version 0.6.4 0.6.5 v0.6.4 junk v9-broken

# written FILE TEXT WANT: the check names WANT ("" = nothing) for TEXT in FILE.
written() {
  rm -f "$tmp/content/"* "$tmp/overrides/"*
  printf '%s\n' "$2" >"$tmp/$1"
  out=$(py 'print(*v.hand_written(Path(sys.argv[1])), sep="\n")' "$tmp")
  case $3 in
    "") [ -z "$out" ] || fail "no problem expected for: $2" ;;
    *) case $out in *"$3"*) ;; *) fail "expected '$3' for: $2" ;; esac ;;
  esac
}
written content/index.md 'This site describes dev, the latest release, v{{version}}. Only v0.2.0 does this.' ""
written content/index.md 'This guide describes **v0.5.1**.' content/index.md:1
written overrides/main.html 'Здесь описана v0.4.0.' overrides/main.html:1

echo "docs-version.test.sh: OK"
