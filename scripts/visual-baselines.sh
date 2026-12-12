#!/usr/bin/env bash
# KIN-155/KIN-293: copies the screenshot baselines a "Visual" CI run re-recorded into web/e2e/__screenshots__
# (`make test-visual-pull`), for one small PR after the merges that changed the UI. A red Visual run uploads them as
# the artifact "visual-baselines"; look at the diffs in its "visual-report" first.
#   scripts/visual-baselines.sh [run-id]   (default: the newest finished Visual run of dev)
set -euo pipefail

root=$(git rev-parse --show-toplevel)
shots=web/e2e/__screenshots__
run=${1:-}

if [[ -z "$run" ]]; then
  # dev is also the head of the release PR: only runs of the branch itself count. Superseded runs end as "cancelled".
  read -r run sha < <(gh run list --workflow visual.yml --branch dev --limit 50 \
    --json databaseId,headSha,event,conclusion \
    --jq '[.[] | select(.event != "pull_request" and (.conclusion == "success" or .conclusion == "failure"))][0]
      | select(.) | "\(.databaseId) \(.headSha)"') || true
  [[ -n "${run:-}" ]] || { echo "no finished Visual run on dev" >&2; exit 1; }
  # The run may be red because of its other job (the demo flow): only the screenshots matter here.
  if [[ "$(gh run view "$run" --json jobs --jq '.jobs[] | select(.name == "visual") | .conclusion')" == success ]]; then
    echo "the screenshots passed in the newest Visual run on dev ($run, ${sha:0:7}): the baselines are up to date"
    exit 0
  fi
else
  sha=$(gh run view "$run" --json headSha --jq .headSha)
fi

# The artifact is the whole set as of that commit: over a branch whose baselines differ it would undo newer ones.
git -C "$root" cat-file -e "$sha^{commit}" 2>/dev/null || git -C "$root" fetch --quiet origin "$sha"
if ! git -C "$root" diff --quiet "$sha" HEAD -- "$shots"; then
  echo "the committed baselines differ between run $run (${sha:0:7}) and HEAD: branch from the current dev, or wait for its newer Visual run" >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if ! gh run download "$run" --name visual-baselines --dir "$tmp"; then
  echo "run $run has no visual-baselines artifact (the screenshots passed, or it failed before them)" >&2
  exit 1
fi
mkdir -p "$root/$shots"
cp -R "$tmp"/. "$root/$shots"/
echo "baselines from run $run (${sha:0:7}) copied into $shots:"
git -C "$root" status --short -- "$shots"
