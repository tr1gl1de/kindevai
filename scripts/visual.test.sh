#!/usr/bin/env bash
# Tests for visual.sh, visual-baselines.sh (KIN-293) and visual-report.sh (KIN-313) against fake docker and gh. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
unset SCREENS VARIANTS VISUAL_CPUS VISUAL_WORKERS RUN
fail=0
check() { case $2 in *"$3"*) ;; *) echo "FAIL: $1: missing '$3' in:"; printf '%s\n' "$2"; fail=1 ;; esac; }
refute() { case $2 in *"$3"*) echo "FAIL: $1: unexpected '$3' in:"; printf '%s\n' "$2"; fail=1 ;; esac; }
code() { [ "$2" = "$3" ] || { echo "FAIL: $1: exit $2, want $3"; fail=1; }; }

# ---- the pinned image is the Playwright version of web/package.json ----
want=$(sed -n 's/.*"@playwright\/test": "\([0-9.]*\)".*/\1/p' "$here/../web/package.json")
check "image version = @playwright/test $want (update IMAGE in scripts/visual.sh)" \
  "$(grep '^IMAGE=' "$here/visual.sh")" "playwright:v$want-noble@sha256:"

# ---- a throwaway checkout with fake docker and gh ----
r="$tmp/repo"
mkdir -p "$tmp/bin" "$r/scripts" "$r/bin/visual" "$r/web/e2e/support" "$r/web/e2e/__screenshots__/desktop-light-en"
cp "$here/visual.sh" "$here/visual-baselines.sh" "$here/visual-report.sh" "$r/scripts/"
printf '  { name: "overview" },\n  { name: "board" },\n' >"$r/web/e2e/support/screens.ts"
printf '#!/bin/sh\n' >"$r/bin/visual/ai-platform"; chmod +x "$r/bin/visual/ai-platform"
echo 'SECRET=1' >"$r/.env"
cat >"$tmp/bin/docker" <<'D'
#!/bin/sh
[ "$1" = info ] && { echo "${FAKE_NCPU:-12}"; exit 0; }
for a in "$@"; do printf '[%s]' "$a"; done
exit "${FAKE_DOCKER_RC:-0}"
D
cat >"$tmp/bin/gh" <<'G'
#!/bin/sh
# run list/view apply the --jq of the caller to fixtures; api serves the artifact list and the zips of $FAKE_ART/<id>
jqarg() { while [ $# -gt 0 ]; do [ "$1" = --jq ] && { echo "$2"; return; }; shift; done; echo .; }
case "$1 $2" in
  "run list") printf '%s' "$FAKE_RUNS" | jq -r "$(jqarg "$@")" ;;
  "run view") case "$*" in *headSha*) echo "$FAKE_SHA" ;; *) printf '{"jobs":%s}' "$FAKE_JOBS" | jq -r "$(jqarg "$@")" ;; esac ;;
  "api --paginate") echo "api $3" >&2; printf '%s' "$FAKE_ARTS" | jq -r "$(jqarg "$@")" ;;
  api\ repos/*) id=$(echo "$2" | sed -n 's|.*/artifacts/\([0-9]*\)/zip|\1|p'); [ -n "$id" ] || exit 1
    python3 -I - "$FAKE_ART/$id" <<'P'
import sys, os, io, zipfile
b = io.BytesIO()
with zipfile.ZipFile(b, "w") as z:
    for d, _, fs in os.walk(sys.argv[1]):
        for f in fs:
            p = os.path.join(d, f); z.write(p, os.path.relpath(p, sys.argv[1]))
sys.stdout.buffer.write(b.getvalue())
P
    ;;
  *) echo "unexpected gh $*" >&2; exit 1 ;;
esac
G
cat >"$tmp/bin/node" <<'N'
#!/bin/sh
echo "tidy: $*"
exit "${FAKE_NODE_RC:-0}"
N
chmod +x "$tmp/bin/docker" "$tmp/bin/gh" "$tmp/bin/node"
export PATH="$tmp/bin:$PATH"

# ---- visual.sh ----
v() { "$r/scripts/visual.sh" "$@" 2>&1; }
out=$(v check); code "check" $? 0
check "isolated: no network" "$out" "[--network][none]"
check "isolated: data in memory" "$out" "[--tmpfs][/work/data:mode=1777]"
check "bounded CPU" "$out" "[--cpus][4]"
check "mounts web" "$out" "[$r/web:/work/web]"
refute "never mounts the checkout (.env)" "$out" "[$r:"
refute "check does not record" "$out" "--update-snapshots"
refute "no filter by default" "$out" "[-g]"
check "fewer CPUs than the limit" "$(FAKE_NCPU=2 v check)" "[--cpus][2]"
check "update re-records the changed ones" "$(v update --last-failed)" "[--update-snapshots=changed][--last-failed]"
out=$(SCREENS="overview board" VARIANTS="desktop-light-en mobile-dark-ru" v check)
check "screens" "$out" "[-g][ (overview|board) looks right]"
check "variants" "$out" "[--project=desktop-light-en][--project=mobile-dark-ru]"
check "terminal alone" "$(SCREENS=terminal v check)" "[--project=terminal][--no-deps]"
out=$(SCREENS="overview bord" v check); code "unknown screen" $? 1
check "unknown screen" "$out" "unknown screen 'bord'"
(FAKE_DOCKER_RC=1 v check >/dev/null); code "differing screens fail the run" $? 1
v >/dev/null; code "no mode" $? 1
# KIN-561: what was recorded is compressed, whether or not the run passed; a comparison touches nothing
check "update tidies the recorded pictures" "$(v update)" "tidy: $r/web/tooling/tidyBaselines.ts"
refute "check tidies nothing" "$(v check)" "tidy:"
out=$(FAKE_DOCKER_RC=1 v update); code "a failed update keeps its exit code" $? 1
check "a failed update is tidied too" "$out" "tidy:"
(FAKE_NODE_RC=1 v update >/dev/null); code "a failed tidying fails the run" $? 1
(FAKE_DOCKER_RC=124 FAKE_NODE_RC=1 v update >/dev/null); code "a failed tidying keeps the exit code of a stopped run" $? 124

# a timeout is not a screenshot difference
out=$(FAKE_DOCKER_RC=124 VISUAL_TIMEOUT=900 v check); code "timeout keeps its exit code" $? 124
check "timeout: says so" "$out" "did not finish in 900s"
m="$r/web/e2e/__screenshots__/INCOMPLETE"
[ -e "$m" ] || { echo "FAIL: a timeout leaves the INCOMPLETE marker"; fail=1; }
v check >/dev/null; [ ! -e "$m" ] || { echo "FAIL: the next run removes the marker"; fail=1; }
check "timeout: configurable inside the container" "$(VISUAL_TIMEOUT=900 v check)" "[timeout][900]"
check "timeout: default of the whole matrix" "$(v check)" "[timeout][5400]"
check "timeout: default of a narrowed run" "$(VARIANTS=desktop-light-en v check)" "[timeout][1500]"
refute "other failures are no timeout" "$(FAKE_DOCKER_RC=1 v check)" "did not finish"
(VISUAL_TIMEOUT=soon v check >/dev/null); code "bad timeout" $? 1

# ---- the CI shards cover the matrix, each variant once ----
want_variants=$(sed -n 's/.*variant("\([a-z]*\)", [A-Za-z]*, theme, "\(en\|ru\)".*/\1 \2/p' "$here/../web/e2e/support/matrix.ts" |
  while read -r size lang; do for t in light dark; do echo "$size-$t-$lang"; done; done | sort)
got_variants=$(sed -n 's/^ *variants: //p' "$here/../.github/workflows/visual.yml" | tr ' ' '\n' | sort)
[ -n "$want_variants" ] && [ "$want_variants" = "$got_variants" ] ||
  { echo "FAIL: the shards of visual.yml must list every variant of matrix.ts exactly once"; echo "want: $want_variants"; echo "got: $got_variants"; fail=1; }
check "a newer push does not cancel a running demo flow (KIN-615)" "$(cat "$here/../.github/workflows/demo-flow.yml")" "cancel-in-progress: false"
check "terminal has its own shard" "$(cat "$here/../.github/workflows/visual.yml")" "screens: terminal"

# ---- visual-baselines.sh ----
g() { git -C "$r" "$@"; }
png="$r/web/e2e/__screenshots__/desktop-light-en/overview.png"
git init -q -b dev "$r"
echo old >"$png"; g add web; g commit -qm one; sha=$(g rev-parse HEAD)
export FAKE_SHA=$sha
pull() { (cd "$r" && scripts/visual-baselines.sh "$@" 2>&1); }
runs() { FAKE_RUNS=$(jq -nc --arg s "$sha" "[$1] | map({databaseId:.[0], headSha:\$s, event:.[1], conclusion:.[2]})"); export FAKE_RUNS; }

# jobs: name, conclusion, startedAt; artifacts: id, name, createdAt (content in $FAKE_ART/<id>)
export FAKE_ART="$tmp/art"
jobs() { FAKE_JOBS=$(jq -nc "[$1] | map({name:.[0], conclusion:.[1], startedAt:(.[2] // \"2026-12-01T10:00:00Z\")})"); export FAKE_JOBS; }
arts() { FAKE_ARTS=$(jq -nc "{artifacts: ([$1] | map({id:.[0], name:.[1], created_at:.[2], expired:false}))}"); export FAKE_ARTS; }
art() { mkdir -p "$FAKE_ART/$1/$2"; echo "$3" >"$FAKE_ART/$1/$2/$4"; } # id variant content file
art 1 desktop-light-en new overview.png
art 2 mobile-dark-en shard2 board.png
art 3 desktop-light-en stale overview.png # an earlier attempt of shard 1
art 4 desktop-light-en old overview.png   # the single artifact of a run before KIN-560
art 5 desktop-light-en part overview.png; echo x >"$FAKE_ART/5/INCOMPLETE"
T1=2026-12-01T10:05:00Z
two='[1,"visual-baselines-light-en","'$T1'"],[2,"visual-baselines-dark-en","'$T1'"]'
jobs '["visual","failure"],["visual-shard (light-en)","failure"],["visual-shard (dark-en)","failure"],["demo-flow","success"]'
arts "$two"

runs '[9,"push",""],[8,"push","cancelled"],[7,"pull_request","failure"],[6,"push","failure"],[5,"push","success"]'
out=$(pull); code "pull" $? 0
check "newest finished run of dev itself" "$out" "runs/6/artifacts"
check "copied" "$(cat "$png")" "new"
check "shards merge into one set" "$(cat "$r/web/e2e/__screenshots__/mobile-dark-en/board.png")" "shard2"
refute "no folder per artifact left" "$(ls "$r/web/e2e/__screenshots__")" "visual-baselines"
g checkout -q -- web; g clean -fdq -- web
arts '[4,"visual-baselines","'$T1'"]'
out=$(pull 5); code "single artifact of an older run" $? 0
check "single artifact of an older run" "$(cat "$png")" "old"
g checkout -q -- web; g clean -fdq -- web
# a re-run of one shard: the older artifact of that name loses, and an artifact older than the shard's start is dropped
arts '[3,"visual-baselines-light-en","2026-12-01T10:01:00Z"],[1,"visual-baselines-light-en","'$T1'"],[2,"visual-baselines-dark-en","'$T1'"]'
out=$(pull 5); code "re-run" $? 0
check "re-run: the newest artifact of a name" "$(cat "$png")" "new"
g checkout -q -- web; g clean -fdq -- web
jobs '["visual","failure"],["visual-shard (light-en)","failure","2026-12-01T10:03:00Z"],["visual-shard (dark-en)","failure","2026-12-01T10:07:00Z"]'
out=$(pull 5); code "dark-en rerun after its artifact" $? 0
check "an artifact older than the latest attempt of its shard is dropped" "$out" "skipping visual-baselines-dark-en"
[ ! -e "$r/web/e2e/__screenshots__/mobile-dark-en/board.png" ] || { echo "FAIL: stale shard artifact was merged"; fail=1; }
g checkout -q -- web; g clean -fdq -- web
arts "$two"
# an unfinished shard
jobs '["visual","failure"],["visual-shard (light-en)","failure"],["visual-shard (dark-en)","cancelled"]'
out=$(pull 5); code "cancelled shard" $? 1
check "cancelled shard is refused" "$out" "visual-shard (dark-en): cancelled"
[ ! -e "$png" ] || [ "$(cat "$png")" = old ] || { echo "FAIL: nothing is copied from an unfinished run"; fail=1; }
out=$(FORCE=1 pull 5); code "cancelled shard, forced" $? 0
g checkout -q -- web; g clean -fdq -- web
jobs '["visual","failure"],["visual-shard (light-en)","failure"],["visual-shard (dark-en)","failure"]'
# a shard stopped by the timeout leaves the INCOMPLETE marker in its artifact
arts '[5,"visual-baselines-light-en","'$T1'"],[2,"visual-baselines-dark-en","'$T1'"]'
out=$(pull 5); code "partial shard" $? 1
check "partial shard is refused" "$out" "partial"
out=$(FORCE=1 pull 5); code "partial shard, forced" $? 0
check "partial shard, forced: copied" "$(cat "$png")" "part"
[ ! -e "$r/web/e2e/__screenshots__/INCOMPLETE" ] || { echo "FAIL: the marker is not a baseline"; fail=1; }
g checkout -q -- web; g clean -fdq -- web
arts "$two"
runs '[6,"push","failure"],[5,"push","failure"]'
jobs '["visual","success"],["visual-shard (light-en)","success"],["demo-flow","failure"]'
out=$(pull); code "only the demo flow is red" $? 0
check "only the demo flow is red" "$out" "up to date"
refute "green: no download" "$out" "artifacts"
jobs '["visual","failure"],["visual-shard (light-en)","failure"],["visual-shard (dark-en)","failure"]'
check "explicit run" "$(pull 42)" "runs/42/artifacts"
g checkout -q -- web; g clean -fdq -- web
runs ''; pull >/dev/null; code "no runs" $? 1
runs '[6,"push","failure"]'
arts ''
pull >/dev/null; code "no artifact" $? 1
arts "$two"
echo newer >"$png"; g commit -qam two
out=$(pull); code "stale set" $? 1
check "stale set is refused" "$out" "differ between run 6"
check "stale set leaves the files" "$(cat "$png")" "newer"

# ---- visual-report.sh ----
report() { "$r/scripts/visual-report.sh" "$@" 2>&1; }
out=$(report changed); code "nothing differs" $? 0
check "nothing differs" "$out" "every screen looks like its baseline"
echo re-recorded >"$png"
mkdir -p "$r/web/e2e/__screenshots__/mobile-dark-ru" "$r/web/e2e/__screenshots__/terminal"
echo first >"$r/web/e2e/__screenshots__/mobile-dark-ru/board.png"
echo first >"$r/web/e2e/__screenshots__/terminal/terminal.png"
out=$(report changed); code "screens differ" $? 1
check "screens differ: count" "$out" "3 screenshots differ"
check "screens differ: a new one counts" "$out" "mobile-dark-ru/board.png"
out=$(FAKE_DOCKER_RC=1 report diffs); code "the comparison fails" $? 1
check "compares the changed screens" "$out" "[-g][ (board|overview) looks right]"
check "in the changed variants" "$out" "[--project=desktop-light-en][--project=mobile-dark-ru]"
check "stops after enough of them" "$out" "[--max-failures=150]"
refute "compares, does not record" "$out" "--update-snapshots"
check "against the committed baselines" "$(cat "$png")" "newer"
[ ! -e "$r/web/e2e/__screenshots__/mobile-dark-ru/board.png" ] || { echo "FAIL: a new baseline stays before the comparison"; fail=1; }
mkdir -p "$r/web/e2e/__screenshots__/terminal"; echo first >"$r/web/e2e/__screenshots__/terminal/terminal.png"
check "only the terminal" "$(report diffs)" "[--project=terminal][--no-deps]"
# prune: the upload holds what changed, not the whole committed set
g checkout -q -- web; g clean -fdq -- web
sh="$r/web/e2e/__screenshots__"
echo c >"$sh/desktop-light-en/board.png"; g add web; g commit -qm three
echo changed >"$png"; mkdir -p "$sh/mobile-dark-ru"; echo fresh >"$sh/mobile-dark-ru/new.png"
report prune >/dev/null; code "prune" $? 0
[ -e "$png" ] && [ -e "$sh/mobile-dark-ru/new.png" ] || { echo "FAIL: prune keeps the changed and new baselines"; fail=1; }
[ ! -e "$sh/desktop-light-en/board.png" ] || { echo "FAIL: prune removes an unchanged committed baseline"; fail=1; }
check "prune: only the changed ones count" "$(report changed)" "2 screenshots differ"
g checkout -q -- web; [ -e "$sh/desktop-light-en/board.png" ] || { echo "FAIL: the committed baselines come back"; fail=1; }
g checkout -q -- web; g clean -fdq -- web; echo x >"$sh/INCOMPLETE"
check "the marker counts as a change (it is uploaded)" "$(report changed)" "INCOMPLETE"
check "the marker is no picture to compare" "$(report diffs)" "no picture differs"
g clean -fdq -- web
report >/dev/null; code "no mode" $? 2

[ "$fail" = 0 ] && echo "visual.sh, visual-baselines.sh, visual-report.sh, shards: all tests passed"
exit "$fail"
