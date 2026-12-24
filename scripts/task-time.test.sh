#!/usr/bin/env bash
# Tests for task-time.sh (KIN-490): flush maps stages to the work item types a project has, and falls back to the default
# type when one is missing, against scripts/fakeyoutrack. Run: make test-scripts
set -u; [ -z "${DEBUG:-}" ] || set -x
here=$(cd "$(dirname "$0")" && pwd)
script="$here/task-time.sh"
tmp=$(mktemp -d)
trap 'for p in ${fake_pids:-}; do kill "$p" 2>/dev/null; done; rm -rf "$tmp"' EXIT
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
  n=$((n + 1)); start_fake "$1"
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

# --- KIN-465: pause/resume, reliable flush, status ---
rcount() { grep -c workItems "$writes"; }
new_repo() { n=$((n + 1)); repo="$tmp/r$n"; git init -q "$repo"; mkdir -p "$repo/.git/kindevai-time"; seg="$repo/.git/kindevai-time/KIN-7.tsv"; }
tt() { (cd "$repo" && "$script" "$@" 2>&1); }
start_fake "Разработка,Тестирование"

# pause excludes paused time: dev 0-600, paused 600-1800, resumed 1800-2100 => 15 min, not 35
new_repo
TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null
TASK_TIME_NOW=600 tt pause KIN-7 >/dev/null
out=$(TASK_TIME_NOW=1000 tt status KIN-7); case "$out" in *"paused: dev"*) ;; *) check "status lacks paused marker: $out";; esac
TASK_TIME_NOW=1800 tt resume KIN-7 >/dev/null
out=$(TASK_TIME_NOW=2100 tt status KIN-7); case "$out" in *"total all       15 min"*) ;; *) check "paused time counted: $out";; esac
case "$out" in *"(open)"*) ;; *) check "status does not show the running segment: $out";; esac
out=$(TASK_TIME_NOW=2100 tt resume KIN-7); [ $? = 0 ] && check "resume without pause succeeded"

: >"$writes"; out=$(TASK_TIME_NOW=2100 tt flush KIN-7 "x"); rc=$?
[ $rc = 0 ] || check "flush after pause/resume exit $rc: $out"
grep -q '"minutes": *15' "$writes" || check "flush posted wrong minutes: $(cat "$writes")"


# flush failure: non-zero, segment file kept unposted, retried; later flush posts exactly once
new_repo; printf 'dev\t1000\t1600\t0\ntest\t2000\t2300\t0\n' >"$seg"; : >"$writes"; : >"$tmp/failpost"
out=$(TASK_TIME_RETRIES=2 TASK_TIME_RETRY_SLEEP=0 tt flush KIN-7 "x"); rc=$?
[ $rc != 0 ] || check "failed flush exited 0: $out"
awk '$4!=0{exit 1}' "$seg" || check "failed flush marked segments posted"
[ -s "$seg" ] || check "failed flush lost the segment file"
case "$out" in *"attempt 1/2"*) ;; *) check "no retry on failure: $out";; esac
rm -f "$tmp/failpost"
out=$(tt flush KIN-7 "x"); [ $? = 0 ] || check "retry flush failed: $out"
[ "$(rcount)" = 2 ] || check "want 2 posts (dev+test) after recovery, got $(rcount)"
out=$(tt flush KIN-7 "x"); [ "$(rcount)" = 2 ] || check "double flush duplicated posts: $(rcount)"

# KIN-465: flush posts only the unposted rest; its summary (and status) must say posted now / previously / total so a
# small last post cannot be mistaken for the whole time, and a type that fails must not hide another type's success
new_repo; printf 'dev\t0\t4800\t1\ntest\t5000\t5300\t0\n' >"$seg"; : >"$writes"
out=$(TASK_TIME_NOW=6000 tt status KIN-7)
case "$out" in *"total all       85 min"*"unposted all       5 min"*) ;; *) check "status does not split total 85 / unposted 5: $out";; esac
out=$(tt flush KIN-7 ""); grep -q '"minutes": *5\b' "$writes" && [ "$(rcount)" = 1 ] || check "flush should post the 5 unposted minutes once: $(cat "$writes")"
case "$out" in *"posted now 5 min, previously posted 80 min, total 85 min"*) ;; *) check "flush summary unclear: $out";; esac
# partial failure: only dev fails -> test stays posted, dev stays unposted
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; : >"$tmp/failpost"
TASK_TIME_RETRIES=1 tt flush KIN-7 "" >/dev/null; rm -f "$tmp/failpost"; : >"$writes"
tt flush KIN-7 "" >/dev/null; [ "$(rcount)" = 1 ] || check "kept segment not posted on next flush: $(rcount)"
# an open segment is posted by flush too
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null; : >"$writes"; TASK_TIME_NOW=1200 tt flush KIN-7 "" >/dev/null
grep -q '"minutes": *20' "$writes" || check "open segment not flushed: $(cat "$writes")"

# double pause is refused with a clear message
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null; TASK_TIME_NOW=60 tt pause KIN-7 >/dev/null
out=$(TASK_TIME_NOW=70 tt pause KIN-7); [ $? != 0 ] && case "$out" in *"already paused"*) ;; *) check "double pause message: $out";; esac

# concurrency: two flushes at once post each segment once
new_repo; printf 'dev\t1000\t1600\t0\ntest\t2000\t2300\t0\n' >"$seg"; : >"$writes"
(cd "$repo" && "$script" flush KIN-7 a >/dev/null 2>&1) & p1=$!
(cd "$repo" && "$script" flush KIN-7 b >/dev/null 2>&1) & p2=$!; wait $p1 $p2
[ "$(rcount)" = 2 ] || check "two concurrent flushes: want 2 posts, got $(rcount)"
# the same with the python lock (macOS has no flock)
new_repo; printf 'dev\t1000\t1600\t0\ntest\t2000\t2300\t0\n' >"$seg"; : >"$writes"
(cd "$repo" && TASK_TIME_NO_FLOCK=1 "$script" flush KIN-7 a >"$tmp/o1" 2>&1) & p1=$!
(cd "$repo" && TASK_TIME_NO_FLOCK=1 "$script" flush KIN-7 b >"$tmp/o2" 2>&1) & p2=$!; wait $p1 $p2
[ "$(rcount)" = 2 ] || check "python lock: want 2 posts, got $(rcount): $(cat "$tmp/o1" "$tmp/o2") / $(cut -c1-160 "$writes")"
# a start during a (retrying) flush is not lost
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; : >"$writes"; : >"$tmp/failpost"
(cd "$repo" && TASK_TIME_RETRY_SLEEP=1 "$script" flush KIN-7 a >/dev/null 2>&1) & p1=$!; sleep 0.5
(cd "$repo" && TASK_TIME_NOW=5000 "$script" start KIN-7 test >/dev/null 2>&1) & p2=$!; sleep 0.5; rm -f "$tmp/failpost"; wait $p1 $p2
grep -q '^test	5000	-	0$' "$seg" || check "segment started during flush was lost: $(cat "$seg")"
[ "$(rcount)" = 1 ] || check "flush during start: want 1 post, got $(rcount)"
awk '$1=="dev"{exit !($4==1)}' "$seg" || check "dev segment not marked posted"
# a crash after the POST, before marking: the next flush must not post again (even with another segment closed since)
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; : >"$writes"
(cd "$repo" && TASK_TIME_CRASH_AFTER_POST=1 "$script" flush KIN-7 a >/dev/null 2>&1); [ $? = 99 ] || check "crash hook did not fire"
printf 'test\t3000\t3300\t0\n' >>"$seg"
out=$(tt flush KIN-7 a); [ "$(rcount)" = 2 ] || check "crash after POST: want 1 dev + 1 new test post, got $(rcount): $(cat "$writes")"
grep -q 'already in YouTrack' <<<"$out" || check "crash recovery not reported: $out"

# TASK_TIME_REPORT=1 posts the flush result as a comment
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; : >"$writes"
out=$(cd "$repo" && TASK_TIME_REPORT=1 "$script" flush KIN-7 a 2>&1)
grep -q '/api/issues/KIN-7/comments .*posted 10m' "$writes" || check "report comment not posted: $(cat "$writes") / $out"

# status works without gawk (date-based formatting)
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; out=$(TASK_TIME_NOW=2000 tt status KIN-7)
case "$out" in *"1970-01-01"*"10 min unposted"*) ;; *) check "status format: $out";; esac

# KIN-550: the whole executor life across worktrees (phase 1 -> pause -> phase 2 -> flush) is recorded; paused time is
# excluded, everything else counted, and a flush from another worktree sees the same segments
new_repo; git -C "$repo" -c user.name=t -c user.email=t@t commit -q --allow-empty -m i
git -C "$repo" worktree add -q "$tmp/wt$n" -b feature/KIN-7-x
ttw() { (cd "$tmp/wt$n" && "$script" "$@" 2>&1); }
TASK_TIME_NOW=0 ttw start KIN-7 research >/dev/null
TASK_TIME_NOW=300 ttw start KIN-7 dev >/dev/null
TASK_TIME_NOW=1500 tt start KIN-7 test >/dev/null
TASK_TIME_NOW=2100 ttw start KIN-7 docs >/dev/null
TASK_TIME_NOW=2400 ttw pause KIN-7 >/dev/null     # READY, waiting for the review: 2400-6000 not counted
TASK_TIME_NOW=6000 tt resume KIN-7 >/dev/null     # phase 2 resumes from another cwd
TASK_TIME_NOW=6600 tt start KIN-7 dev >/dev/null  # review fixes
TASK_TIME_NOW=7200 tt start KIN-7 docs >/dev/null
: >"$writes"; out=$(TASK_TIME_NOW=7500 ttw flush KIN-7 "x"); rc=$?
[ $rc = 0 ] || check "cross-worktree flush exit $rc: $out"
case "$out" in *"total 65 min"*) ;; *) check "active time lost: want total 65 min: $out";; esac

# KIN-550: a task whose stages were never started (no dev segment) is called out by flush, not silently under-recorded
new_repo; printf 'docs\t1000\t1600\t0\n' >"$seg"
out=$(tt flush KIN-7 a)
case "$out" in *"WARNING"*"no dev segment"*) ;; *) check "missing stages not flagged: $out";; esac

# KIN-550: flush while paused says the paused time since the pause is not counted
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null; TASK_TIME_NOW=600 tt pause KIN-7 >/dev/null
out=$(TASK_TIME_NOW=5000 tt flush KIN-7 a)
case "$out" in *"WARNING"*"paused"*) ;; *) check "flush while paused not flagged: $out";; esac

# research opened and nothing else ever started: no dev, one stage type -> both flagged, in the summary line
new_repo; TASK_TIME_NOW=0 tt start KIN-7 research >/dev/null
out=$(TASK_TIME_NOW=600 tt flush KIN-7 a)
case "$out" in *"flush summary"*"WARNING"*"no dev segment"*"only one stage type"*) ;; *) check "lone research not flagged in the summary: $out";; esac
# ... and in the issue comment
new_repo; TASK_TIME_NOW=0 tt start KIN-7 research >/dev/null; : >"$writes"
TASK_TIME_NOW=600 TASK_TIME_REPORT=1 tt flush KIN-7 a >/dev/null
grep -q 'comments .*WARNING' "$writes" || check "warning missing from the report comment: $(cat "$writes")"

# a healthy run has no warning; a second flush of an already flushed task posts nothing and exits 0
new_repo; TASK_TIME_NOW=0 tt start KIN-7 research >/dev/null; TASK_TIME_NOW=300 tt start KIN-7 dev >/dev/null
out=$(TASK_TIME_NOW=900 tt flush KIN-7 a); case "$out" in *WARNING*) check "healthy flush warned: $out";; esac
: >"$writes"; out=$(TASK_TIME_NOW=1000 tt flush KIN-7 a); rc=$?
[ $rc = 0 ] && [ "$(rcount)" = 0 ] || check "re-flush rc=$rc posted $(rcount): $out"

# start of the type already running is a no-op: one segment, not two
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null; TASK_TIME_NOW=100 tt start KIN-7 dev >/dev/null
[ "$(wc -l <"$seg")" = 1 ] || check "repeated start split the segment: $(cat "$seg")"

# start while paused ends the pause loudly and counts from now (phase 2 without a resume)
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null; TASK_TIME_NOW=600 tt pause KIN-7 >/dev/null
out=$(TASK_TIME_NOW=5000 tt start KIN-7 dev); case "$out" in *WARNING*paused*) ;; *) check "start while paused silent: $out";; esac
out=$(TASK_TIME_NOW=5300 tt status KIN-7); case "$out" in *"total all       15 min"*) ;; *) check "start while paused: $out";; esac

# a segment open for hours (dead executor) is flagged by flush and pause
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null
out=$(TASK_TIME_NOW=36000 tt pause KIN-7); case "$out" in *WARNING*"10 h old"*) ;; *) check "stale pause not flagged: $out";; esac
new_repo; TASK_TIME_NOW=0 tt start KIN-7 dev >/dev/null
out=$(TASK_TIME_NOW=36000 tt flush KIN-7 a); case "$out" in *WARNING*"10 h old"*) ;; *) check "stale flush not flagged: $out";; esac

# a worktree created long before the executor starts (pre-existing worktree): nothing is recorded until `start`
new_repo; git -C "$repo" -c user.name=t -c user.email=t@t commit -q --allow-empty -m i; git -C "$repo" worktree add -q "$tmp/pre$n" -b feature/KIN-7-p
[ ! -s "$seg" ] || check "worktree creation recorded time: $(cat "$seg")"

# no yt.py: flush says so, exits 1, keeps the segments unposted
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"
out=$(cd "$repo" && YT_PY=/nonexistent/yt.py "$script" flush KIN-7 a 2>&1); rc=$?
[ $rc = 1 ] && case "$out" in *"yt.py not found, set YT_PY"*) true;; *) false;; esac || check "missing yt.py: rc=$rc $out"
grep -q '	0$' "$seg" || check "missing yt.py: segment marked posted"

# KIN-635: of several plugin versions in the cache the numerically newest yt.py is used (1.10.0, not 1.9.0), as
# yt_article.py does. The older stubs refuse to work.
cache="$tmp/plugin-home/.claude/plugins/cache/youtrack-plugin/youtrack"
for v in 1.2.0 1.9.0 1.10.0; do
  mkdir -p "$cache/$v/skills/youtrack/scripts"
  if [ "$v" = 1.10.0 ]; then cp "$tmp/yt.py" "$cache/$v/skills/youtrack/scripts/yt.py"
  else printf 'import sys\nsys.exit("stale yt.py %s")\n' "$v" >"$cache/$v/skills/youtrack/scripts/yt.py"; fi
done
new_repo; printf 'dev\t1000\t1600\t0\n' >"$seg"; : >"$writes"
out=$(cd "$repo" && env -u YT_PY HOME="$tmp/plugin-home" TASK_TIME_RETRIES=1 "$script" flush KIN-7 a 2>&1); rc=$?
[ "$rc" = 0 ] && [ "$(rcount)" = 1 ] || check "newest yt.py not used: rc=$rc $out"

[ "$fail" = 0 ] && echo "task-time.test.sh: ok"
exit "$fail"
