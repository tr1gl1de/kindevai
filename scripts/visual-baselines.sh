#!/usr/bin/env bash
# KIN-155/KIN-293: copies the screenshot baselines a "Visual" CI run re-recorded into web/e2e/__screenshots__
# (`make test-visual-pull`), for one small PR after the merges that changed the UI. A red Visual run uploads them as
# the artifacts "visual-baselines-<shard>" (one per shard of the variants, KIN-560; merged here); look at the diffs in its "visual-report" first.
#   scripts/visual-baselines.sh [run-id]   (default: the newest finished Visual run of dev)
#   FORCE=1  take the set although a shard did not finish (timed out, cancelled): the missing screens stay as committed
# Refused without FORCE: a shard job that is neither success nor failure, or an artifact with the INCOMPLETE marker
# visual.sh writes when its run is stopped by the timeout. After a re-run of one shard only artifacts newer than that
# shard's latest attempt count, and of two with one name the newer wins.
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
  if [[ "$(gh run view "$run" --json jobs --jq '[.jobs[] | select(.name == "visual") | .conclusion] | first // ""')" == success ]]; then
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
jobs=$(gh run view "$run" --json jobs --jq '.jobs')
bad=$(jq -r '.[] | select(.name | startswith("visual-shard")) | select(.conclusion != "success" and .conclusion != "failure") | "\(.name): \(.conclusion)"' <<<"$jobs")
if [[ -n "$bad" && -z "${FORCE:-}" ]]; then
  echo "run $run: a shard did not finish, its baselines are missing or partial (FORCE=1 takes what exists):" >&2
  echo "$bad" >&2
  exit 1
fi

# One artifact per shard (visual-baselines-<shard>) or, in a run before KIN-560, the single "visual-baselines". Shards
# hold different variants, so the merge never has two files for one path. A re-run of a shard leaves the older artifact
# of that name in the run: the newest per name wins, and one older than the shard's latest start is dropped.
arts=$(gh api --paginate "repos/{owner}/{repo}/actions/runs/$run/artifacts" \
  --jq '.artifacts[] | select(.expired | not) | select(.name | startswith("visual-baselines")) | "\(.created_at) \(.id) \(.name)"' | sort -r)
mkdir -p "$tmp/merged"
declare -A seen=()
n=0
while read -r created id name; do
  [[ -n "${id:-}" && -z "${seen[$name]:-}" ]] || continue
  seen[$name]=1
  started=$(jq -r --arg n "visual-shard (${name#visual-baselines-})" '[.[] | select(.name == $n) | .startedAt] | first // ""' <<<"$jobs")
  if [[ -n "$started" && "$created" < "$started" ]]; then
    echo "skipping $name: older than the latest attempt of its shard"
    continue
  fi
  gh api "repos/{owner}/{repo}/actions/artifacts/$id/zip" >"$tmp/$id.zip"
  python3 -I -m zipfile -e "$tmp/$id.zip" "$tmp/x/$name"
  cp -R "$tmp/x/$name"/. "$tmp/merged"/
  n=$((n + 1))
done <<<"$arts"
if [[ $n = 0 ]]; then
  echo "run $run has no visual-baselines artifact (the screenshots passed, or it failed before them)" >&2
  exit 1
fi
if [[ -e "$tmp/merged/INCOMPLETE" ]]; then
  rm -f "$tmp/merged/INCOMPLETE"
  if [[ -z "${FORCE:-}" ]]; then
    echo "run $run: a shard stopped at its timeout, so its baselines are partial (FORCE=1 takes what exists)" >&2
    exit 1
  fi
fi
mkdir -p "$root/$shots"
cp -R "$tmp/merged"/. "$root/$shots"/
echo "baselines from run $run (${sha:0:7}) copied into $shots:"
git -C "$root" status --short -- "$shots"
