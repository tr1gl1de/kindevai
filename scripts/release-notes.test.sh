#!/usr/bin/env bash
# Tests for release-notes.sh (KIN-236) against a throwaway git repo and a fake gh. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/release-notes.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
unset GITHUB_SERVER_URL GITHUB_REPOSITORY # in Actions these would become the default -r
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t
fail=0
check() { # check <description> <haystack> <needle>
  case $2 in *"$3"*) ;; *) echo "FAIL: $1: missing '$3' in:"; printf '%s\n' "$2"; fail=1 ;; esac
}
refute() {
  case $2 in *"$3"*) echo "FAIL: $1: unexpected '$3'"; fail=1 ;; esac
}

# ---- fake gh: lists PR 2 (with a label and an upgrade note) and PR 99 (not in the range), not PRs 1 and 3 ----
mkdir -p "$tmp/bin"
cat >"$tmp/bin/gh" <<'GH'
#!/bin/sh
echo "$*" >>"$FAKE_GH_LOG"
[ "$1 $2" = "pr list" ] || { echo "unexpected" >&2; exit 1; }
[ -z "${FAKE_GH_FAIL:-}" ] || { echo "HTTP 502" >&2; exit 1; }
cat <<'JSON'
[{"number":2,"title":"KIN-2: render markdown in tasks","body":"Upgrade note: Rebuild the search index.","labels":[{"name":"fix"}],"author":{"login":"dev","is_bot":false},"headRefName":"feature/KIN-2-md","baseRefName":"dev"},
 {"number":99,"title":"KIN-99: merged elsewhere, not in this range","body":"","labels":[],"author":{"login":"dev","is_bot":false},"headRefName":"feature/KIN-99-x","baseRefName":"dev"}]
JSON
GH
chmod +x "$tmp/bin/gh"
export FAKE_GH_LOG="$tmp/gh.log" PATH="$tmp/bin:$PATH"

# ---- repo: v0.1.0, then PRs merged into dev, then the release merge dev -> main ----
r="$tmp/repo"
git init -q -b main "$r"
g() { git -C "$r" "$@"; }
g commit -q --allow-empty -m "KIN-0: old work"
g tag -a v0.1.0 -m v0.1.0
g commit -q --allow-empty -m "KIN-0: before the tag is not in the notes"
g tag -d v0.1.0 >/dev/null; g tag -a v0.1.0 -m v0.1.0
g checkout -q -b dev
pr() { # pr <number> <branch> <title> [file]
  g checkout -q -b "$2" dev
  if [ -n "${4:-}" ]; then mkdir -p "$r/$(dirname "$4")"; echo x >"$r/$4"; g add "$4"; fi
  g commit -q --allow-empty -m "$3" -m "BREAKING CHANGE: ${5:-}"
  g checkout -q dev
  g merge -q --no-ff "$2" -m "Merge pull request #$1 from acme/$2" -m "$3"
}
pr 1 feature/KIN-1-pools "KIN-1: add runner pools [minor]" internal/platform/db/migrations/0007_pools.sql "pool config moved"
pr 2 feature/KIN-2-md "KIN-2: render markdown in tasks"
pr 3 dependabot/go_modules/x "build(deps): bump x from 1 to 2"
g checkout -q main
g merge -q --no-ff dev -m "Merge pull request #4 from acme/dev" -m "Release"

out=$(cd "$r" && "$script" -v v0.2.0 -r https://github.com/acme/app 2>"$tmp/err"); rc=$?
[ "$rc" = 0 ] || { echo "FAIL: exit $rc: $(cat "$tmp/err")"; fail=1; }
check "feature from git when gh fails" "$out" "- Add runner pools (KIN-1, [#1](https://github.com/acme/app/pull/1))"
check "PR details from gh (label fix)" "$out" "## Исправления / Fixes"
check "PR details from gh (summary)" "$out" "- Render markdown in tasks (KIN-2, [#2](https://github.com/acme/app/pull/2))"
check "upgrade note from the PR body" "$out" "- Rebuild the search index. (KIN-2, [#2](https://github.com/acme/app/pull/2))"
check "breaking change from commits" "$out" "**Breaking:** pool config moved"
check "migration detected" "$out" '`0007_pools.sql`'
check "dependabot branch is maintenance" "$out" "<details><summary>Обслуживание / Maintenance (1)</summary>"
check "compare link" "$out" "**Full changelog:** https://github.com/acme/app/compare/v0.1.0...v0.2.0"
refute "release PR excluded" "$out" "Release"
refute "work before the tag excluded" "$out" "KIN-0"
refute "PRs outside the range left out" "$out" "KIN-99"
since=$(date -u -d "$(TZ=UTC git -C "$r" log -1 --date=format-local:%Y-%m-%d --format=%cd v0.1.0) -1 day" +%Y-%m-%d)
check "one gh call, from the UTC day before the base tag" "$(cat "$FAKE_GH_LOG")" "pr list --state merged --limit 1000 --search merged:>=$since"
[ "$(wc -l <"$FAKE_GH_LOG")" -eq 1 ] || { echo "FAIL: expected one gh call"; fail=1; }

out=$(cd "$r" && FAKE_GH_FAIL=1 "$script" 2>"$tmp/err") || { echo "FAIL: gh down: $(cat "$tmp/err")"; fail=1; }
check "gh down: still notes from git" "$out" "- Render markdown in tasks (KIN-2, #2)"
check "gh down: warning" "$(cat "$tmp/err")" "gh pr list failed"

# No previous tag: everything in history; no compare link.
g tag -d v0.1.0 >/dev/null
out=$(cd "$r" && "$script" -r https://github.com/acme/app 2>"$tmp/err") || { echo "FAIL: no tag: $(cat "$tmp/err")"; fail=1; }
check "no tag includes all PRs" "$out" "Add runner pools"
refute "no tag has no compare link" "$out" "Full changelog"
refute "no tag: the first release lists no migrations to back up for" "$out" "New database migrations"

# The release job runs after tagging: HEAD's own tag is the release being described, not its base.
g tag -a v0.1.0 "$(g rev-list -n1 --grep '^KIN-0: before' HEAD)" -m v0.1.0
g tag -a v0.2.0 -m v0.2.0
out=$(cd "$r" && "$script" -v v0.2.0 -r https://github.com/acme/app 2>"$tmp/err") || { echo "FAIL: tagged: $(cat "$tmp/err")"; fail=1; }
check "HEAD's own tag is not the base" "$out" "Add runner pools"
check "tagged: compare from the previous tag" "$out" "compare/v0.1.0...v0.2.0"

# A dry run on dev: the last release tag sits on main's merge commit, which dev does not contain. The notes still
# start at that tag (git log tag..HEAD), not at the beginning of history.
g checkout -q dev
pr 5 feature/KIN-5-export "KIN-5: add exports"
out=$(cd "$r" && "$script" -v v0.2.1 -r https://github.com/acme/app 2>"$tmp/err") || { echo "FAIL: dev: $(cat "$tmp/err")"; fail=1; }
check "dev: new PR listed" "$out" "Add exports (KIN-5"
refute "dev: released PRs left out" "$out" "Add runner pools"
check "dev: compare from the last tag" "$out" "compare/v0.2.0...v0.2.1"

# KIN-295: a release branch, and hand-written highlights for the version being released.
pr 6 feature/KIN-6-queue "KIN-6: add a queue page"
mkdir -p "$r/docs/releases"; printf '# Highlights of v0.3.0\n' >"$r/docs/releases/v0.3.0.md"
g add docs/releases/v0.3.0.md; g commit -q -m "KIN-7: highlights"
g checkout -q -b release/v0.3.0
g checkout -q main
g merge -q --no-ff release/v0.3.0 -m "Merge pull request #7 from acme/release/v0.3.0" -m "[minor] Release v0.3.0: exports"
out=$(cd "$r" && "$script" -v v0.3.0 -r https://github.com/acme/app 2>"$tmp/err") || { echo "FAIL: highlights: $(cat "$tmp/err")"; fail=1; }
[ "$(printf '%s\n' "$out" | head -n1)" = "# Highlights of v0.3.0" ] || { echo "FAIL: highlights are not first: $out"; fail=1; }
check "highlights: generated list is collapsed" "$out" "<details><summary>Все изменения по задачам / All changes by issue</summary>"
check "highlights: PRs still listed" "$out" "Add a queue page (KIN-6"
refute "release branch PR excluded" "$out" "pull/7)"
out=$(cd "$r" && "$script" -v v0.3.1 -r https://github.com/acme/app 2>"$tmp/err") || { echo "FAIL: no highlights: $(cat "$tmp/err")"; fail=1; }
refute "highlights of another version are not used" "$out" "Highlights of"
refute "without highlights nothing is collapsed" "$out" "All changes by issue"

[ "$fail" = 0 ] && echo "release-notes.sh: all tests passed"
exit "$fail"
