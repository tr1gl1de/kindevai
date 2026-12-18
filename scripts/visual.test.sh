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
case "$1 $2" in
  "run list") while [ "$1" != --jq ]; do shift; done; printf '%s' "$FAKE_RUNS" | jq -r "$2" ;;
  "run view") case "$*" in *headSha*) echo "$FAKE_SHA" ;; *) echo "${FAKE_VISUAL_JOB:-failure}" ;; esac ;;
  "run download") echo "download $3" >&2; [ -z "${FAKE_NO_ARTIFACT:-}" ] || exit 1
    case "$*" in *"--pattern visual-baselines*"*) ;; *) echo "download without the shard pattern" >&2; exit 1 ;; esac
    while [ "$1" != --dir ]; do shift; done; d=$2
    if [ -n "${FAKE_FLAT:-}" ]; then # a run before KIN-560: one artifact, no folder per artifact
      mkdir -p "$d/desktop-light-en"; echo new >"$d/desktop-light-en/overview.png"
    else # shards: a folder per artifact, a different variant in each
      mkdir -p "$d/visual-baselines-light-en/desktop-light-en" "$d/visual-baselines-dark-en/mobile-dark-en"
      echo new >"$d/visual-baselines-light-en/desktop-light-en/overview.png"
      echo shard2 >"$d/visual-baselines-dark-en/mobile-dark-en/board.png"
    fi ;;
  *) echo "unexpected gh $*" >&2; exit 1 ;;
esac
G
chmod +x "$tmp/bin/docker" "$tmp/bin/gh"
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

# a timeout is not a screenshot difference
out=$(FAKE_DOCKER_RC=124 VISUAL_TIMEOUT=900 v check); code "timeout keeps its exit code" $? 124
check "timeout: says so" "$out" "did not finish in 900s"
check "timeout: configurable inside the container" "$(VISUAL_TIMEOUT=900 v check)" "[timeout][900]"
check "timeout: default" "$(v check)" "[timeout][1500]"
refute "other failures are no timeout" "$(FAKE_DOCKER_RC=1 v check)" "did not finish"
(VISUAL_TIMEOUT=soon v check >/dev/null); code "bad timeout" $? 1

# ---- the CI shards cover the matrix, each variant once ----
want_variants=$(sed -n 's/.*variant("\([a-z]*\)", [A-Za-z]*, theme, "\(en\|ru\)".*/\1 \2/p' "$here/../web/e2e/support/matrix.ts" |
  while read -r size lang; do for t in light dark; do echo "$size-$t-$lang"; done; done | sort)
got_variants=$(sed -n 's/^ *variants: //p' "$here/../.github/workflows/visual.yml" | tr ' ' '\n' | sort)
[ -n "$want_variants" ] && [ "$want_variants" = "$got_variants" ] ||
  { echo "FAIL: the shards of visual.yml must list every variant of matrix.ts exactly once"; echo "want: $want_variants"; echo "got: $got_variants"; fail=1; }
check "terminal has its own shard" "$(cat "$here/../.github/workflows/visual.yml")" "screens: terminal"

# ---- visual-baselines.sh ----
g() { git -C "$r" "$@"; }
png="$r/web/e2e/__screenshots__/desktop-light-en/overview.png"
git init -q -b dev "$r"
echo old >"$png"; g add web; g commit -qm one; sha=$(g rev-parse HEAD)
export FAKE_SHA=$sha
pull() { (cd "$r" && scripts/visual-baselines.sh "$@" 2>&1); }
runs() { FAKE_RUNS=$(jq -nc --arg s "$sha" "[$1] | map({databaseId:.[0], headSha:\$s, event:.[1], conclusion:.[2]})"); export FAKE_RUNS; }

runs '[9,"push",""],[8,"push","cancelled"],[7,"pull_request","failure"],[6,"push","failure"],[5,"push","success"]'
out=$(pull); code "pull" $? 0
check "newest finished run of dev itself" "$out" "download 6"
check "copied" "$(cat "$png")" "new"
check "shards merge into one set" "$(cat "$r/web/e2e/__screenshots__/mobile-dark-en/board.png")" "shard2"
refute "no folder per artifact left" "$(ls "$r/web/e2e/__screenshots__")" "visual-baselines"
g checkout -q -- web; g clean -fdq -- web
out=$(FAKE_FLAT=1 pull 5); code "single artifact of an older run" $? 0
check "single artifact of an older run" "$(cat "$png")" "new"
g checkout -q -- web; g clean -fdq -- web
runs '[6,"push","failure"],[5,"push","failure"]'
out=$(FAKE_VISUAL_JOB=success pull); code "only the demo flow is red" $? 0
check "only the demo flow is red" "$out" "up to date"
runs '[6,"push","success"],[5,"push","failure"]'
out=$(FAKE_VISUAL_JOB=success pull); code "green" $? 0
check "green: nothing to pull" "$out" "up to date"
refute "green: no download" "$out" "download"
check "explicit run" "$(pull 42)" "download 42"
g checkout -q -- web; g clean -fdq -- web
runs ''; pull >/dev/null; code "no runs" $? 1
runs '[6,"push","failure"]'
FAKE_NO_ARTIFACT=1 pull >/dev/null; code "no artifact" $? 1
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
report >/dev/null; code "no mode" $? 2

[ "$fail" = 0 ] && echo "visual.sh, visual-baselines.sh, visual-report.sh, shards: all tests passed"
exit "$fail"
