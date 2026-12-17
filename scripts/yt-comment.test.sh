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

# review findings (KIN-490): transport and file-read hardening
no_tb() { case "$1" in *Traceback*) check "traceback: $1";; esac; }
: >"$writes"
out=$(YOUTRACK_URL=http://example.com "$script" KIN-3 "x" 2>&1); rc=$?
[ "$rc" != 0 ] || check "plain http to a remote host accepted"
case "$out" in *https*) ;; *) check "http refusal does not mention https: $out";; esac
out=$(YOUTRACK_URL=ftp://127.0.0.1 "$script" KIN-3 "x" 2>&1); [ $? != 0 ] || check "ftp url accepted"

python3 - "$tmp" <<'PY' &
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        self.send_response(307); self.send_header("Location", "http://127.0.0.1:1/x"); self.end_headers()
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
open(sys.argv[1] + "/redir.port", "w").write(str(s.server_port)); s.serve_forever()
PY
redir_pid=$!
for _ in $(seq 50); do [ -s "$tmp/redir.port" ] && break; sleep 0.1; done
out=$(YOUTRACK_URL="http://127.0.0.1:$(cat "$tmp/redir.port")" "$script" KIN-3 "x" 2>&1); rc=$?
kill "$redir_pid" 2>/dev/null
[ "$rc" != 0 ] || check "redirect followed"
no_tb "$out"

for bad in /etc/passwd "$HOME/.env" "$tmp/k.pem" "$tmp/id.key" "$HOME/.ssh/id_rsa" "$HOME/.config/x/y" "$tmp/../../etc/hostname"; do
  mkdir -p "$(dirname "$bad")" 2>/dev/null; [ -e "$bad" ] || printf TOPSECRETVALUE >"$bad" 2>/dev/null
  out=$("$script" KIN-3 "@$bad" 2>&1); rc=$?
  [ "$rc" != 0 ] || check "@$bad accepted"
  case "$out" in *TOPSECRETVALUE*) check "@$bad content leaked";; esac
done
[ ! -s "$writes" ] || check "refused file was posted: $(cat "$writes")"

printf '\377\376\000bad' >"$tmp/bin.md"
out=$("$script" KIN-3 "@$tmp/bin.md" 2>&1); rc=$?; [ "$rc" != 0 ] || check "binary file accepted"; no_tb "$out"
out=$(printf '\377\376' | "$script" KIN-3 - 2>&1); rc=$?; [ "$rc" != 0 ] || check "binary stdin accepted"; no_tb "$out"

: >"$writes"
# the URL and the token come from one source: an env URL must not pair with a repo .env token
mkdir -p "$tmp/home/.config/youtrack"; printf 'YOUTRACK_URL=https://other.invalid\nYOUTRACK_TOKEN=file-token-xyz\n' >"$tmp/home/.config/youtrack/.env"
out=$(HOME="$tmp/home" YOUTRACK_TOKEN= "$script" KIN-3 "x" 2>&1); rc=$?
case "$out" in *file-token-xyz*) check "token printed";; esac
[ ! -s "$writes" ] || check "mixed sources posted to the env URL"

[ "$fail" = 0 ] && echo "yt-comment.test.sh: ok"
exit "$fail"
