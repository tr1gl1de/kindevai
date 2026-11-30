#!/usr/bin/env bash
# Tests for next-version.sh (KIN-127) against throwaway git repos. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/next-version.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp" GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t

fail=0
n=0
repo() { n=$((n + 1)); r="$tmp/r$n"; git init -q -b main "$r"; }
commit() { git -C "$r" commit -q --allow-empty -m "$1"; }
tag() { git -C "$r" tag -a "$1" -m "$1"; }
expect() { # expect <description> <want stdout> <want exit> <args...>
  local d=$1 want=$2 code=$3; shift 3
  local got rc
  got=$(cd "$r" && "$script" "$@" 2>/dev/null); rc=$?
  if [ "$got" != "$want" ] || [ "$rc" != "$code" ]; then
    echo "FAIL: $d: got '$got' (exit $rc), want '$want' (exit $code)"; fail=1
  fi
}

repo; commit "KIN-1: first"
expect "first release is v0.1.0" v0.1.0 0

repo; commit a; tag v0.1.0; commit "KIN-2: fix"
expect "default bump is patch" v0.1.1 0

repo; commit a; tag v0.1.0; commit "KIN-3: add a thing [minor]"; commit "KIN-4: fix"
expect "[minor] in any commit bumps minor" v0.2.0 0

repo; commit a; tag v1.4.2; commit "KIN-5: drop the old API [major]"
expect "[major] bumps major" v2.0.0 0

repo; commit a; tag v1.4.2; printf 'KIN-6: x\n\nBREAKING CHANGE: config renamed\n' >"$tmp/m"; git -C "$r" commit -q --allow-empty -F "$tmp/m"
expect "BREAKING CHANGE footer bumps major" v2.0.0 0

repo; commit a; tag v0.1.0; printf 'KIN-8: docs\n\nexplains the [minor] and [major] markers\n' >"$tmp/m"; git -C "$r" commit -q --allow-empty -F "$tmp/m"
expect "markers in a plain commit body do not count" v0.1.1 0

repo; commit a; tag v0.1.0; git -C "$r" checkout -q -b dev; commit "KIN-9: x"; git -C "$r" checkout -q main
printf 'Merge pull request #5 from o/dev\n\nRelease attachments [minor]\n' >"$tmp/m"; git -C "$r" merge -q --no-ff -F "$tmp/m" dev
expect "[minor] in the merge commit's PR title counts" v0.2.0 0

repo; commit a; tag v0.1.0; printf 'KIN-10: x\n\nsee the old BREAKING CHANGE notes\n' >"$tmp/m"; git -C "$r" commit -q --allow-empty -F "$tmp/m"
expect "BREAKING CHANGE only as a footer line" v0.1.1 0

repo; commit a; tag v0.1.0; commit "minor [minor]"; tag v0.2.0; commit "KIN-7: fix"
expect "markers before the last tag do not count" v0.2.1 0

repo; commit a; tag v0.9.0; commit b; tag v0.10.0; commit c
expect "highest tag by version order, not text" v0.10.1 0

repo; commit a; tag v1.0.0; commit b; tag v1.1.0-rc.1; commit c
expect "pre-release tags are ignored" v1.0.1 0

repo; commit a; tag v1.0.0; commit b
expect "explicit minor" v1.1.0 0 minor
expect "explicit major" v2.0.0 0 major
expect "explicit patch ignores markers" v1.0.1 0 patch
expect "unknown bump fails" "" 2 huge

repo; commit a; tag v1.0.0
expect "HEAD already tagged: nothing to release" "" 0

if [ "$fail" -eq 0 ]; then echo "next-version.sh: all tests passed"; fi
exit "$fail"
