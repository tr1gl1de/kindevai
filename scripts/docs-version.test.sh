#!/bin/sh
# Tests docs/site/version_check.py (KIN-642): the site's version is written in one place and does not lag behind the
# latest release. Uses a fake site folder; needs python3 only.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/content" "$tmp/overrides"

# check VERSION REQUIRE_TAGS TAG... prints the problems.
check() {
  PYTHONDONTWRITEBYTECODE=1 python3 - "$here/../docs/site" "$tmp" "$@" <<'PY'
import sys
from pathlib import Path

sys.path.insert(0, sys.argv[1])
import version_check

print("\n".join(version_check.problems(sys.argv[3], Path(sys.argv[2]), sys.argv[5:], sys.argv[4] == "1")))
PY
}
fail() { echo "FAIL: $1" >&2; echo "$out" >&2; exit 1; }
clean() { out=$(check "$@"); [ -z "$out" ] || fail "no problem expected for: $*"; }
broken() { want=$1; shift; out=$(check "$@"); case $out in *"$want"*) ;; *) fail "expected '$want' for: $*" ;; esac; }

printf 'This site describes dev, ahead of v{{version}}. Only v0.2.0 does this.\n' >"$tmp/content/index.md"
clean 0.6.5 1 v0.6.4 v0.6.5
clean 0.6.6 1 v0.6.5                    # a release being prepared
clean 0.6.10 1 v0.6.9 v0.7.0-rc1        # numbers, not strings; pre-releases do not count
clean 0.6.5 0                           # no tags, outside CI
broken "latest release is 0.6.10" 0.6.9 1 v0.6.9 v0.6.10
broken "no release tags" 0.6.5 1
broken "must look like 1.2.3" "" 1 v0.6.5

printf 'This guide describes **v0.5.1**.\n' >"$tmp/content/index.md"
broken "content/index.md:1" 0.6.5 1 v0.6.5
: >"$tmp/content/index.md"
printf 'Здесь описана v0.4.0.\n' >"$tmp/overrides/main.html"
broken "overrides/main.html:1" 0.6.5 1 v0.6.5

echo "docs-version.test.sh: OK"
