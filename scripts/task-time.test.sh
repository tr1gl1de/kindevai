#!/usr/bin/env bash
# Tests for task-time.sh (KIN-490): flush maps stages to the work item types a project has, and falls back to the default
# type when one is missing, against scripts/fakeyoutrack. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/task-time.sh"
tmp=$(mktemp -d)
trap '[ -z "${fake_pid:-}" ] || kill "$fake_pid" 2>/dev/null; rm -rf "$tmp"' EXIT
export NO_PROXY='*' no_proxy='*'
. "$here/fakeyt.lib.sh"

# stand-in for the youtrack plugin's yt.py: `api METHOD path [-P k=v] [-D -]`, JSON on stdout, non-zero on HTTP errors
cat >"$tmp/yt.py" <<'PY'
import os, sys, urllib.request, urllib.parse
if os.environ.get("FAIL_LOOKUP") and "timeTrackingSettings" in sys.argv[3]: sys.exit("401 unauthorized")
a = sys.argv[2:]
method, path, params, data = a[0], a[1], [], None
for i, x in enumerate(a):
    if x == "-P": params.append(a[i + 1])
    if x == "-D": data = sys.stdin.read().encode()
url = os.environ["YOUTRACK_URL"] + "/api/" + path.lstrip("/") + ("?" + urllib.parse.urlencode([tuple(p.split("=", 1)) for p in params]) if params else "")
req = urllib.request.Request(url, method=method, data=data, headers={"Content-Type": "application/json"})
sys.stdout.write(urllib.request.urlopen(req).read().decode())
PY
export YT_PY="$tmp/yt.py"

fail=0
check() { echo "FAIL: $*"; fail=1; }
n=0
# flush_case <types the project has> <stage> -> prints the recorded work item request; exit code of flush in $rc
flush_case() {
  n=$((n + 1)); [ -z "${fake_pid:-}" ] || kill "$fake_pid" 2>/dev/null; start_fake "$1"
  local repo="$tmp/r$n"; git init -q "$repo"
  # a closed 10-minute segment of the stage, not yet posted
  mkdir -p "$repo/.git/kindevai-time"; printf '%s\t1000\t1600\t0\n' "$2" >"$repo/.git/kindevai-time/KIN-7.tsv"
  out=$(cd "$repo" && "$script" flush KIN-7 "done" 2>&1); rc=$?
  req=$(cat "$writes")
}

flush_case "Разработка,Тестирование,Документирование" dev
[ "$rc" = 0 ] || check "existing type: flush exit $rc: $out"
echo "$req" | grep -q '"type": *{"id": *"tt-0"}' || check "existing type not used: $req / $out"
echo "$req" | grep -q '"minutes": *10' || check "minutes lost: $req"

flush_case "Разработка,Тестирование,Документирование" research
[ "$rc" = 0 ] || check "missing type 'Исследование' (KIN-470): flush exit $rc: $out"
echo "$req" | grep -q 'workItems' || check "missing type: nothing posted: $out"
echo "$req" | grep -q '"type"' && check "missing type: a type was sent, want the default: $req"
awk '$4!=1{exit 1}' "$tmp/r$n/.git/kindevai-time/KIN-7.tsv" || check "segment not marked posted"

flush_case "Development,Testing" dev
[ "$rc" = 0 ] || check "english type names: flush exit $rc: $out"
echo "$req" | grep -q '"type": *{"id": *"tt-0"}' || check "english alias for dev not matched: $req"

flush_case "" test
[ "$rc" = 0 ] || check "project without types: flush exit $rc: $out"
echo "$req" | grep -q 'workItems' || check "no types: nothing posted"

FAIL_LOOKUP=1 flush_case "Разработка" dev
[ "$rc" = 0 ] || check "failed type lookup: flush exit $rc: $out"
case "$out" in *"lookup failed"*) ;; *) check "failed lookup not told apart from a missing type: $out";; esac
echo "$req" | grep -q 'workItems' || check "failed lookup: nothing posted"
flush_case "Разработка" dev
case "$out" in *"lookup failed"*) check "warning on a successful lookup: $out";; esac

[ "$fail" = 0 ] && echo "task-time.test.sh: ok"
exit "$fail"
