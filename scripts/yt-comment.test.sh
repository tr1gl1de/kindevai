#!/usr/bin/env bash
# Tests for yt-comment.py (KIN-490) against scripts/fakeyoutrack. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/yt-comment.py"
tmp=$(mktemp -d)
trap '[ -z "${fake_pid:-}" ] || kill "$fake_pid" 2>/dev/null; rm -rf "$tmp"' EXIT
export NO_PROXY='*' no_proxy='*'
. "$here/fakeyt.lib.sh"
start_fake ""
cd "$tmp" || exit 1   # not a git repo: the script must not find the real repo .env
export HOME="$tmp"
fail=0
check() { echo "FAIL: $*"; fail=1; }

out=$("$script" KIN-3 "Plan: three bullets" 2>&1); rc=$?
[ "$rc" = 0 ] || check "literal text: exit $rc: $out"
grep -q '^/api/issues/KIN-3/comments .*Plan: three bullets' "$writes" || check "literal text not posted: $(cat "$writes")"

: >"$writes"; printf 'from stdin\nsecond line\n' | "$script" KIN-4 - >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] || check "stdin: exit $rc"
grep -q '^/api/issues/KIN-4/comments .*from stdin' "$writes" || check "stdin not posted"

: >"$writes"; printf 'from a file' >"$tmp/c.md"; "$script" KIN-5 "@$tmp/c.md" >/dev/null 2>&1; rc=$?
[ "$rc" = 0 ] || check "@file: exit $rc"
grep -q '^/api/issues/KIN-5/comments .*from a file' "$writes" || check "@file not posted"

: >"$writes"
for empty in "" "   " ; do
  out=$("$script" KIN-3 "$empty" 2>&1); rc=$?
  [ "$rc" != 0 ] || check "empty text '$empty' accepted"
done
printf '\n \n' | "$script" KIN-3 - >/dev/null 2>&1 && check "blank stdin accepted"
[ ! -s "$writes" ] || check "empty text was posted: $(cat "$writes")"

out=$("$script" KIN-999 "hello" 2>&1); rc=$?
[ "$rc" != 0 ] || check "unknown issue: exit 0"
[ ! -s "$writes" ] || check "unknown issue was posted"

out=$("$script" notanid "hello" 2>&1); [ $? != 0 ] || check "bad issue id accepted"

out=$("$script" KIN-3 "x" 2>&1; "$script" KIN-999 "x" 2>&1)
case "$out" in *secret-token-value*) check "token printed: $out";; esac

out=$(YOUTRACK_URL= YOUTRACK_TOKEN= "$script" KIN-3 "x" 2>&1); rc=$?
[ "$rc" != 0 ] || check "missing credentials: exit 0"

[ "$fail" = 0 ] && echo "yt-comment.test.sh: ok"
exit "$fail"
