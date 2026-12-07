#!/usr/bin/env bash
# KIN-155: copies the screenshot baselines the "Visual" CI job recorded for the current branch into
# web/e2e/__screenshots__ (`make test-visual-pull`). When the visual job fails it re-records the changed screenshots
# on CI's pinned Linux + Chromium and uploads them as the artifact "visual-baselines"; review the diffs in the
# "visual-report" artifact, then pull, commit and push.
#   scripts/visual-baselines.sh [run-id]   (default: the newest failed Visual run of this branch)
set -euo pipefail

root=$(git rev-parse --show-toplevel)
dest="$root/web/e2e/__screenshots__"
branch=$(git rev-parse --abbrev-ref HEAD)
run=${1:-}

if [[ -z "$run" ]]; then
  read -r run sha < <(gh run list --workflow visual.yml --branch "$branch" --status failure --limit 1 \
    --json databaseId,headSha --jq '.[0] | "\(.databaseId) \(.headSha)"') || true
  if [[ -z "${run:-}" || "$run" == "null" ]]; then
    echo "no failed Visual CI run for branch $branch: push first, and wait for the run (a green run has nothing to pull)" >&2
    exit 1
  fi
  if [[ "$sha" != "$(git rev-parse HEAD)" ]]; then
    echo "warning: the newest failed Visual run ($run) is for ${sha:0:7}, HEAD is $(git rev-parse --short HEAD)" >&2
  fi
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if ! gh run download "$run" --name visual-baselines --dir "$tmp"; then
  echo "run $run has no visual-baselines artifact (the visual job passed, is still running, or failed before screenshots)" >&2
  exit 1
fi
mkdir -p "$dest"
cp -R "$tmp"/. "$dest"/
echo "baselines from run $run copied into web/e2e/__screenshots__:"
git -C "$root" status --short -- web/e2e/__screenshots__
