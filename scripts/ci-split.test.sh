#!/usr/bin/env bash
# Tests for ci-changes.sh and go-shard.sh (KIN-355): what a pull request may skip in CI, and that no Go package is lost
# when CI splits the tests.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
fail=0
bad() { echo "FAIL: $*"; fail=1; }

# changes <want go> <want web> <want code> <file>...
changes() {
  local want="go=$1 web=$2 code=$3" got; shift 3
  got=$(printf '%s\n' "$@" | "$here/ci-changes.sh" | paste -sd' ')
  [ "$got" = "$want" ] || bad "$* -> $got, want $want"
}
changes false false false docs/architecture.md .claude/rules/go.md CLAUDE.md docs/releases/v1.0.0.md
changes false true  false README.md                       # web tests read both READMEs
changes false true  false docs/demo/README.ru.md docs/brand/telegram/bot-profile.json docs/site/content/index.md
changes false true  false docs/design/calm-ui.md
changes false true  true  web/src/app/App.tsx web/package-lock.json
changes false true  true  docs/x.md web/src/app/App.tsx
changes true  true  true  internal/platform/db/db.go      # web tests read Go sources and golden files
changes true  true  true  web/embed.go
changes true  true  true  web/dist/placeholder.html       # embedded into the Go binary
changes true  true  true  web/src/app/App.tsx go.mod
changes true  true  true  internal/runner/testdata/README.md
for f in Makefile .github/workflows/ci.yml .github/actions/go/action.yml scripts/ci-changes.sh Dockerfile LICENSE install.sh deploy/runner/x.service \
  docs.go something-new 'web/src/a b.go' '"docs/\321\204.md"'; do
  changes true true true "$f"
done
changes true true true ""                                 # no list of files: check everything

# ---- go-shard.sh: every package in exactly one part ----
pkgs=$(printf 'example.com/m/%s\n' cmd/ai-platform cmd/x internal/platform/bootstrap internal/platform/db internal/a internal/b internal/c internal/d)
for n in 1 2 3 5; do
  all=$(for i in $(seq 1 "$n"); do "$here/go-shard.sh" "$i/$n" <<<"$pkgs"; done)
  [ "$(sort <<<"$all")" = "$(sort <<<"$pkgs")" ] || bad "$n parts do not add up to the list: $all"
done
first=$("$here/go-shard.sh" 1/2 <<<"$pkgs")
grep -q cmd/ai-platform <<<"$first" && ! grep -q platform/bootstrap <<<"$first" || bad "the two slowest packages share a part: $first"
for arg in 0/2 3/2 2 x/2 ''; do
  ! "$here/go-shard.sh" "$arg" <<<"$pkgs" >/dev/null 2>&1 || bad "go-shard.sh accepts '$arg'"
done
! "$here/go-shard.sh" 1/2 </dev/null >/dev/null 2>&1 || bad "go-shard.sh accepts an empty list"
! "$here/go-shard.sh" 2/2 <<<"example.com/m/only" >/dev/null 2>&1 || bad "go-shard.sh gives an empty part"

[ "$fail" -ne 0 ] || echo "ci-changes.sh and go-shard.sh tests: ok"
exit "$fail"
