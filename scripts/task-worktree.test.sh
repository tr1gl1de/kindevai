#!/usr/bin/env bash
# Tests for task-worktree.sh --prune. Each case builds a throwaway origin + clone under a temp dir, with fake `gh`
# (merged PRs come from $tmp/merged-prs: "<branch> <headRefOid>" lines) and fake `docker` on PATH, so no network,
# real repository or real worktree is touched. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/task-worktree.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

mkdir -p "$tmp/bin" "$tmp/home"
cat >"$tmp/bin/gh" <<'EOF'
#!/usr/bin/env bash
# fake: gh pr list --state merged --base <b> --head <branch> --json headRefOid --jq '.[].headRefOid'
[ "$1 $2" = "pr list" ] || exit 1
head=
while [ $# -gt 0 ]; do [ "$1" = --head ] && head=$2; shift; done
[ -f "$FAKE_GH_MERGED" ] || exit 0
awk -v b="$head" '$1==b{print $2}' "$FAKE_GH_MERGED"
EOF
printf '#!/usr/bin/env bash\nexit 0\n' >"$tmp/bin/docker"
chmod +x "$tmp/bin/gh" "$tmp/bin/docker"

export PATH="$tmp/bin:$PATH" HOME="$tmp/home" GIT_CONFIG_NOSYSTEM=1 FAKE_GH_MERGED="$tmp/merged-prs"
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
unset BASE

fail=0
check() { # check <description> <command...>
  local d=$1; shift
  if ! "$@"; then echo "FAIL: $d"; fail=1; fi
}

# setup: fresh origin (bare, default branch dev) + clone in $repo with one commit on dev.
setup() {
  local c=$tmp/case-$1
  rm -rf "$c"; mkdir -p "$c"; : >"$FAKE_GH_MERGED"
  git init -q --bare -b dev "$c/origin.git"
  git clone -q "$c/origin.git" "$c/repo" 2>/dev/null
  repo=$c/repo
  printf '.claude/worktrees/\n.worktree.env\ndata/\n' >"$repo/.gitignore"
  echo base >"$repo/file.txt"
  git -C "$repo" add -A && git -C "$repo" commit -qm base && git -C "$repo" push -q origin dev
}
new_task() { (cd "$repo" && "$script" "$1" "$2" >/dev/null 2>&1); } # new_task KIN-n slug
wt() { echo "$repo/.claude/worktrees/$1"; }
commit_in() { # commit_in <dir> <file>: commit a change and push the branch
  echo "$2" >"$1/$2" && git -C "$1" add -A && git -C "$1" commit -qm "$2" && git -C "$1" push -q -u origin HEAD 2>/dev/null
}
advance_dev() { # another task lands on origin/dev (merge commit), so dev moves on
  local o=$tmp/other; rm -rf "$o"
  git clone -q "$(git -C "$repo" remote get-url origin)" "$o" 2>/dev/null
  git -C "$o" checkout -qb other && echo x >"$o/other.txt" && git -C "$o" add -A && git -C "$o" commit -qm other
  git -C "$o" checkout -q dev && git -C "$o" merge -q --no-ff -m "merge other" other && git -C "$o" push -q origin dev
}
merge_into_dev() { # merge_into_dev <branch>: what `gh pr merge --merge` does on GitHub
  local o=$tmp/merger; rm -rf "$o"
  git clone -q "$(git -C "$repo" remote get-url origin)" "$o" 2>/dev/null
  git -C "$o" merge -q --no-ff -m "merge $1" "origin/$1" && git -C "$o" push -q origin dev
}
prune() { (cd "$repo" && "$script" --prune "$@" 2>&1); }
has_branch() { git -C "$repo" rev-parse --verify --quiet "refs/heads/$1" >/dev/null; }
no_branch() { ! has_branch "$1"; }
has_dir() { [ -d "$1" ]; }
no_dir() { [ ! -d "$1" ]; }
contains() { grep -q -- "$2" <<<"$1"; }

# 1. A just-created worktree (branch has no commits of its own, points at origin/dev) is kept.
setup fresh
new_task KIN-9001 fresh
out=$(prune)
check "fresh worktree kept" has_dir "$(wt KIN-9001)"
check "fresh branch kept" has_branch feature/KIN-9001-fresh

# 2. A fresh worktree with uncommitted and untracked work is kept with its files, and the skip is reported.
setup dirty-fresh
new_task KIN-9002 dirty
echo edit >>"$(wt KIN-9002)/file.txt"; echo new >"$(wt KIN-9002)/untracked.txt"
out=$(prune)
check "dirty fresh worktree kept" has_dir "$(wt KIN-9002)"
check "tracked edit survives" grep -q edit "$(wt KIN-9002)/file.txt"
check "untracked file survives" test -f "$(wt KIN-9002)/untracked.txt"

# 3. A fresh branch fast-forwarded to a newer origin/dev still has no commits of its own: kept.
setup ff
new_task KIN-9003 ff
advance_dev
git -C "$(wt KIN-9003)" fetch -q origin && git -C "$(wt KIN-9003)" merge -q --ff-only origin/dev
git -C "$repo" fetch -q origin
out=$(prune)
check "fast-forwarded fresh branch kept" has_branch feature/KIN-9003-ff
check "fast-forwarded fresh worktree kept" has_dir "$(wt KIN-9003)"

# 4. A branch merged into dev with a merge commit is pruned (worktree with only ignored files, and branch).
setup merged
new_task KIN-9004 merged
commit_in "$(wt KIN-9004)" feature.txt
mkdir -p "$(wt KIN-9004)/data" && echo db >"$(wt KIN-9004)/data/x.db"
merge_into_dev feature/KIN-9004-merged
out=$(prune)
check "merged worktree removed" no_dir "$(wt KIN-9004)"
check "merged branch deleted" no_branch feature/KIN-9004-merged
check "prune reported" contains "$out" "pruning feature/KIN-9004-merged"

# 5. A merged branch whose worktree has uncommitted work is skipped, reported, and nothing is forced.
setup merged-dirty
new_task KIN-9005 md
commit_in "$(wt KIN-9005)" feature.txt
merge_into_dev feature/KIN-9005-md
echo wip >"$(wt KIN-9005)/wip.txt"
out=$(prune)
check "dirty merged worktree kept" test -f "$(wt KIN-9005)/wip.txt"
check "dirty merged branch kept" has_branch feature/KIN-9005-md
check "skip reported" contains "$out" "skip feature/KIN-9005-md"

# 6. A squash-merged PR (tip not an ancestor of dev) is pruned when gh reports a merged PR with that head.
setup squash
new_task KIN-9006 sq
commit_in "$(wt KIN-9006)" feature.txt
echo "feature/KIN-9006-sq $(git -C "$repo" rev-parse feature/KIN-9006-sq)" >"$FAKE_GH_MERGED"
out=$(prune)
check "squash-merged worktree removed" no_dir "$(wt KIN-9006)"
check "squash-merged branch deleted" no_branch feature/KIN-9006-sq

# 7. A merged PR whose branch got further local commits afterwards is kept (the new commits are not merged).
setup after-merge
new_task KIN-9007 am
commit_in "$(wt KIN-9007)" feature.txt
echo "feature/KIN-9007-am $(git -C "$repo" rev-parse feature/KIN-9007-am)" >"$FAKE_GH_MERGED"
echo more >"$(wt KIN-9007)/more.txt" && git -C "$(wt KIN-9007)" add -A && git -C "$(wt KIN-9007)" commit -qm more
out=$(prune)
check "branch with commits after merged PR kept" has_branch feature/KIN-9007-am

# 8. An unmerged branch whose remote branch is gone (e.g. PR closed) is kept.
setup gone
new_task KIN-9008 gone
commit_in "$(wt KIN-9008)" feature.txt
git -C "$repo" push -q origin --delete feature/KIN-9008-gone
out=$(prune)
check "unmerged gone branch kept" has_branch feature/KIN-9008-gone
check "unmerged gone worktree kept" has_dir "$(wt KIN-9008)"

# 9. --dry-run reports but removes nothing.
setup dry
new_task KIN-9009 dry
commit_in "$(wt KIN-9009)" feature.txt
merge_into_dev feature/KIN-9009-dry
out=$(prune --dry-run)
check "dry-run reports" contains "$out" "would prune feature/KIN-9009-dry"
check "dry-run keeps worktree" has_dir "$(wt KIN-9009)"
check "dry-run keeps branch" has_branch feature/KIN-9009-dry

# 9b. KIN-635: a mistyped --dry-run (or any extra argument) is a usage error, never a real prune.
for args in --dryrun -n dry-run '--dry-run --force'; do
  # shellcheck disable=SC2086 # several arguments on purpose
  out=$(prune $args); rc=$?
  check "--prune $args: exit 2" test "$rc" -eq 2
  check "--prune $args: usage" contains "$out" "usage:"
  check "--prune $args: keeps worktree" has_dir "$(wt KIN-9009)"
  check "--prune $args: keeps branch" has_branch feature/KIN-9009-dry
done

# 10. A merged branch without a worktree is deleted; a fresh one next to it is kept.
setup no-worktree
new_task KIN-9010 nw
commit_in "$(wt KIN-9010)" feature.txt
merge_into_dev feature/KIN-9010-nw
git -C "$repo" worktree remove "$(wt KIN-9010)"
new_task KIN-9011 fresh
out=$(prune)
check "merged branch without worktree deleted" no_branch feature/KIN-9010-nw
check "fresh neighbour kept" has_dir "$(wt KIN-9011)"

# 11. A branch with unknown creation point (no taskbase, reflog expired) pointing at an already merged feature
#     commit has no commits of its own that we can prove: kept (fail closed).
setup unknown-base
new_task KIN-9012 merged
commit_in "$(wt KIN-9012)" feature.txt
merge_into_dev feature/KIN-9012-merged
git -C "$repo" branch feature/KIN-9013-copy feature/KIN-9012-merged
git -C "$repo" config --unset branch.feature/KIN-9013-copy.taskbase 2>/dev/null
git -C "$repo" reflog expire --expire=now --expire-unreachable=now --all
out=$(prune --dry-run)
check "unknown creation point kept" contains "$out" "keep feature/KIN-9013-copy"
check "merged branch still pruned" contains "$out" "would prune feature/KIN-9012-merged"

# 12. Parallel creation (KIN-546): N invocations at once all succeed and never overlap in the critical section; each
#     worktree gets .worktree.env and its own taskbase; git config stays readable; the lock is a kernel lock, so no
#     stale lock can block anyone. The detector claims a marker dir inside the critical section: an overlap leaves a
#     record. Negative control: with locking disabled the detector must see an overlap.
overlap_hook='if ! mkdir "$OVERLAP_DIR/in" 2>/dev/null; then echo overlap >>"$OVERLAP_DIR/overlaps"; else sleep 0.3; rmdir "$OVERLAP_DIR/in"; fi'
parallel_run() { # parallel_run <case> <ids...>: start all at once; sets pfail
  local pids=() i
  rm -rf "$tmp/ov-$1"; mkdir -p "$tmp/ov-$1"
  for i in "${@:2}"; do
    (cd "$repo" && OVERLAP_DIR="$tmp/ov-$1" TASK_WORKTREE_IN_LOCK="$overlap_hook" "$script" "KIN-$i" "par$i" >"$tmp/par$i.log" 2>&1) &
    pids+=($!)
  done
  pfail=0
  for i in "${pids[@]}"; do wait "$i" || pfail=1; done
}
setup parallel
parallel_run locked 951 952 953 954 955 956 957 958
check "parallel invocations all exit 0" test $pfail -eq 0
check "parallel: no overlap in the critical section" test ! -e "$tmp/ov-locked/overlaps"
for i in 951 952 953 954 955 956 957 958; do
  check "parallel KIN-$i has .worktree.env" test -s "$(wt KIN-$i)/.worktree.env"
  check "parallel KIN-$i has taskbase" git -C "$repo" config --get "branch.feature/KIN-$i-par$i.taskbase" >/dev/null
done
check "parallel: git config is readable" git -C "$repo" config --list >/dev/null

setup parallel-python # the macOS path: python3 fcntl.flock re-exec
export TASK_WORKTREE_NO_FLOCK=1
parallel_run py 961 962 963 964 965 966
unset TASK_WORKTREE_NO_FLOCK
check "python lock path: all exit 0" test $pfail -eq 0
check "python lock path: no overlap" test ! -e "$tmp/ov-py/overlaps"
for i in 961 962 963 964 965 966; do check "python lock path KIN-$i created" test -s "$(wt KIN-$i)/.worktree.env"; done

setup control # negative control: the detector must catch overlap when locking is off
export TASK_WORKTREE_NO_LOCK=1
parallel_run off 971 972 973 974
unset TASK_WORKTREE_NO_LOCK
check "negative control: detector sees overlap without the lock" test -s "$tmp/ov-off/overlaps"

# A live holder blocks the next creation until it lets go; a killed holder leaves nothing behind.
setup holder
lockfile=$repo/.git/task-worktree.lock
rm -f "$tmp/held" "$tmp/release"
flock "$lockfile" sh -c 'touch "$1"; while [ ! -e "$2" ]; do sleep 0.05; done' sh "$tmp/held" "$tmp/release" &
holder=$!
while [ ! -e "$tmp/held" ]; do sleep 0.05; done
new_task KIN-9591 live &
waiter=$!
sleep 1.5
check "live holder: creation waits" test ! -e "$(wt KIN-9591)/.worktree.env"
touch "$tmp/release"; wait $holder; wait $waiter
check "waiter proceeds once the holder lets go" test -s "$(wt KIN-9591)/.worktree.env"
rm -f "$tmp/held"
flock "$lockfile" sh -c 'touch "$1"; exec sleep 60' sh "$tmp/held" &
holder=$!
while [ ! -e "$tmp/held" ]; do sleep 0.05; done
pkill -9 -P "$holder" 2>/dev/null; kill -9 "$holder" 2>/dev/null; { wait "$holder"; } 2>/dev/null
new_task KIN-9592 killed
check "killed holder leaves no stale lock" test -s "$(wt KIN-9592)/.worktree.env"

# KIN-635: .worktreeinclude never aborts the creation, and every worktree ends up with its isolation file.
mkdir -p "$tmp/bsd"
cat >"$tmp/bsd/cp" <<'EOF'
#!/bin/sh
for a in "$@"; do case $a in --*) echo "cp: illegal option -- $a" >&2; exit 64 ;; esac; done # BSD cp has no long options
exec /bin/cp "$@"
EOF
chmod +x "$tmp/bsd/cp"
setup include-missing
printf '# ignored local files\n.env\n' >"$repo/.worktreeinclude"
check "no .env: creation succeeds" new_task KIN-9601 noenv
check "no .env: .worktree.env written" test -s "$(wt KIN-9601)/.worktree.env"
printf '# nothing yet\n' >"$repo/.worktreeinclude"
check "only comments in .worktreeinclude: creation succeeds" new_task KIN-9602 comments
setup include-present
printf '.env\nmissing.local\n' >"$repo/.worktreeinclude"
echo KEY=1 >"$repo/.env"
PATH="$tmp/bsd:$PATH" new_task KIN-9603 bsd; rc=$?
check "BSD cp: creation succeeds" test "$rc" -eq 0
check "BSD cp: .env copied" grep -qx KEY=1 "$(wt KIN-9603)/.env"
check "BSD cp: .worktree.env written" test -s "$(wt KIN-9603)/.worktree.env"
# "exists": a missing isolation file (an earlier aborted run) is written; existing files are never overwritten.
rm -f "$(wt KIN-9603)/.worktree.env"; echo KEY=local >"$(wt KIN-9603)/.env"
check "exists: succeeds" new_task KIN-9603 bsd
check "exists: .worktree.env restored" grep -qx 'COMPOSE_PROJECT_NAME=kindevai-kin-9603' "$(wt KIN-9603)/.worktree.env"
check "exists: local .env kept" grep -qx KEY=local "$(wt KIN-9603)/.env"
echo KINDEV_PORT=1 >"$(wt KIN-9603)/.worktree.env"; new_task KIN-9603 bsd
check "exists: own .worktree.env kept" grep -qx KINDEV_PORT=1 "$(wt KIN-9603)/.worktree.env"

# KIN-635: run from inside a task worktree, everything still happens under the main checkout.
setup from-worktree
new_task KIN-9701 outer
out=$(cd "$(wt KIN-9701)" && "$script" KIN-9702 inner 2>&1)
check "from a worktree: created under the main checkout" test -s "$(wt KIN-9702)/.worktree.env"
check "from a worktree: nothing nested" no_dir "$(wt KIN-9701)/.claude"
check "from a worktree: main path reported" contains "$out" "worktree: .*/repo/.claude/worktrees/KIN-9702$"
check "from a worktree: next step is a usable path" contains "$out" "next:     cd /.*/repo/.claude/worktrees/KIN-9702 "
(cd "$(wt KIN-9701)" && "$script" --remove KIN-9702) >/dev/null 2>&1
check "from a worktree: --remove removes the sibling" no_dir "$(wt KIN-9702)"
# the python lock path re-executes the script: a relative path to it must survive the change to the root
mkdir -p "$repo/tools" "$repo/sub/dir" && cp "$script" "$repo/tools/tw.sh"
(cd "$repo/sub/dir" && TASK_WORKTREE_NO_FLOCK=1 ../../tools/tw.sh KIN-9703 relative) >/dev/null 2>&1
check "python lock, relative script path from a subdirectory" test -s "$(wt KIN-9703)/.worktree.env"

[ $fail -eq 0 ] && echo "task-worktree.sh tests: ok"
exit $fail
