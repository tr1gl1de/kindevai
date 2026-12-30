#!/usr/bin/env bash
# What can the changed files affect (KIN-355)? Reads paths from stdin, one per line; prints for $GITHUB_OUTPUT:
#   go    Go tests and integration tests
#   web   web tests (they also read Go sources, golden files, the READMEs and parts of docs/)
#   code  lint, vulnerability scan, builds
# Only paths listed here may skip anything: a path nobody thought of, or no path at all, turns everything on.
set -euo pipefail
go=false web=false code=false seen=false
while IFS= read -r f; do
  [ -n "$f" ] || continue
  seen=true
  case "$f" in
    *.go | web/dist/*) go=true ;;
    web/*) web=true code=true ;;
    README.md | README.ru.md | docs/demo/* | docs/brand/* | docs/design/* | docs/site/*) web=true ;;
    docs/* | .claude/*.md | CLAUDE.md) ;;
    *) go=true ;;
  esac
done
if [ "$go" = true ] || [ "$seen" = false ]; then go=true web=true code=true; fi
printf 'go=%s\nweb=%s\ncode=%s\n' "$go" "$web" "$code"
