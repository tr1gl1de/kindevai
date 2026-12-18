#!/usr/bin/env bash
# KIN-155/KIN-293: copies the screenshot baselines a "Visual" CI run re-recorded into web/e2e/__screenshots__
# (`make test-visual-pull`), for one small PR after the merges that changed the UI. A red Visual run uploads them as
# the artifacts "visual-baselines-<shard>" (one per shard of the variants, KIN-560; merged here); look at the diffs in its "visual-report" first.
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
  if [[ "$(gh run view "$run" --json jobs --jq '[.jobs[] | select(.name | startswith("visual")) | .conclusion] | if length > 0 and all(. == "success") then "success" else "failure" end')" == success ]]; then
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
# One artifact per shard (visual-baselines-<shard>, each in its own folder) or, in a run before KIN-560, the single
# "visual-baselines" (flat). Shards hold different variants, so the merge never has two files for one path.
if ! gh run download "$run" --pattern 'visual-baselines*' --dir "$tmp/dl"; then
  echo "run $run has no visual-baselines artifact (the screenshots passed, or it failed before them)" >&2
  exit 1
fi
mkdir -p "$tmp/merged"
for d in "$tmp"/dl/*; do
  [ -e "$d" ] || continue
  if [[ -d $d && $(basename "$d") == visual-baselines* ]]; then cp -R "$d"/. "$tmp/merged"/; else cp -R "$d" "$tmp/merged"/; fi
done
mkdir -p "$root/$shots"
cp -R "$tmp/merged"/. "$root/$shots"/
echo "baselines from run $run (${sha:0:7}) copied into $shots:"
git -C "$root" status --short -- "$shots"
