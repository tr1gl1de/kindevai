#!/usr/bin/env bash
# KIN-293: runs the visual suite (web/playwright.config.ts) in the pinned Playwright container, so a laptop, an agent's
# worktree and CI draw the same pixels (same Chromium, fonts and hinting). `make test-visual*` builds the app first.
#   scripts/visual.sh check|update [playwright args]
#   SCREENS="overview board"  only these screens (names from web/e2e/support/screens.ts, or just "terminal")
#   VARIANTS="desktop-light-en mobile-dark-ru"  only these variants (default: all)
#   VISUAL_CPUS (4), VISUAL_WORKERS (2, CI 3)  limits, so several worktrees can run at once
#   VISUAL_TIMEOUT  seconds the whole run may take inside the container (KIN-560): 1500 with SCREENS or VARIANTS, 5400 for
#                   everything (KIN-631: an hour with 2 workers when many screens differ). CI runs one shard of the
#                   variants per job (.github/workflows/visual.yml) with its own limit.
# The container has no network, its own port and its own data directory in memory: parallel runs never meet. It sees
# only web/ and the built binary, not the rest of the checkout (.env).
set -euo pipefail

# Same version as @playwright/test in web/package.json (scripts/visual.test.sh checks it). After a bump, take the digest
# from `docker buildx imagetools inspect mcr.microsoft.com/playwright:v<version>-noble` and re-record the baselines.
IMAGE=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5

root=$(cd "$(dirname "$0")/.." && pwd)
binary="$root/bin/visual/ai-platform"
die() { echo "visual: $*" >&2; exit 1; }

mode=${1:-}
args=()
case $mode in
  check) ;;
  update) args+=(--update-snapshots=changed) ;;
  *) die "usage: scripts/visual.sh check|update [playwright args]" ;;
esac
shift

read -ra screens <<<"${SCREENS:-}"
read -ra variants <<<"${VARIANTS:-}"
if [ "${screens[*]-}" = terminal ]; then
  args+=(--project=terminal --no-deps) # its own project, which otherwise runs the whole matrix first
elif [ "${#screens[@]}" -gt 0 ]; then
  for s in "${screens[@]}"; do
    if [[ ! $s =~ ^[a-z0-9-]+$ ]] || ! grep -q "name: \"$s\"" "$root/web/e2e/support/screens.ts"; then
      die "unknown screen '$s' (names: web/e2e/support/screens.ts; run \"terminal\" on its own)"
    fi
  done
  names=$(IFS='|'; echo "${screens[*]}")
  args+=(-g " ($names) looks right") # the leading space: "overview" is not "state-error-overview"
fi
for v in ${variants[@]+"${variants[@]}"}; do args+=("--project=$v"); done

[ -x "$binary" ] || die "bin/visual/ai-platform is missing: run it through make test-visual"
ncpu=$(docker info --format '{{.NCPU}}') || die "Docker is not running (the suite needs its pinned container)"
cpus=${VISUAL_CPUS:-4}
[ "$cpus" -le "$ncpu" ] || cpus=$ncpu

# --init + timeout: a killed or stuck run never leaves browsers behind. --ipc=host: Chromium needs more than Docker's
# 64 MB of shared memory. Not exec: exit 124 (the timeout) gets its own message, and what was recorded so far stays in
# web/e2e/__screenshots__ for the workflow to upload.
narrowed=${screens[*]-}${variants[*]-}
limit=${VISUAL_TIMEOUT:-$([ -n "$narrowed" ] && echo 1500 || echo 5400)}
[[ $limit =~ ^[1-9][0-9]*$ ]] || die "VISUAL_TIMEOUT must be a number of seconds, got '$limit'"
marker="$root/web/e2e/__screenshots__/INCOMPLETE"
rm -f "$marker" # of an earlier stopped run
rc=0
docker run --rm --init --network none --ipc=host --cpus "$cpus" --memory 6g \
  --user "$(id -u):$(id -g)" --env HOME=/tmp --env CI="${CI:-}" --env VISUAL_WORKERS="${VISUAL_WORKERS:-}" \
  --tmpfs /work/data:mode=1777 \
  --volume "$root/web:/work/web" --volume "$binary:/work/bin/ai-platform:ro" --workdir /work/web \
  "$IMAGE" timeout "$limit" node node_modules/@playwright/test/cli.js test ${args[@]+"${args[@]}"} "$@" || rc=$?
if [ "$rc" = 124 ]; then
  echo "visual: the run did not finish in ${limit}s and was stopped (not a screenshot difference): narrow it with VARIANTS/SCREENS, or raise VISUAL_TIMEOUT. What was recorded so far is kept." >&2
  # The marker travels with the uploaded baselines: `make test-visual-pull` refuses a partial set (FORCE=1 overrides).
  mkdir -p "$(dirname "$marker")" && echo "stopped by VISUAL_TIMEOUT=${limit}s" >"$marker"
fi
# KIN-561: what was recorded is compressed without losing a pixel, and a picture with the committed pixels goes back.
if [ "$mode" = update ]; then
  node "$root/web/tooling/tidyBaselines.ts" || {
    echo "visual: the recorded pictures could not be compressed" >&2
    [ "$rc" != 0 ] || rc=1 # the run's own code says more (124: stopped by the timeout)
  }
fi
exit "$rc"
