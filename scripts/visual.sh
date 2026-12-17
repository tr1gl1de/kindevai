#!/usr/bin/env bash
# KIN-293: runs the visual suite (web/playwright.config.ts) in the pinned Playwright container, so a laptop, an agent's
# worktree and CI draw the same pixels (same Chromium, fonts and hinting). `make test-visual*` builds the app first.
#   scripts/visual.sh check|update [playwright args]
#   SCREENS="overview board"  only these screens (names from web/e2e/support/screens.ts, or just "terminal")
#   VARIANTS="desktop-light-en mobile-dark-ru"  only these variants (default: all)
#   VISUAL_CPUS (4), VISUAL_WORKERS (2, CI 3)  limits, so several worktrees can run at once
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
# 64 MB of shared memory.
exec docker run --rm --init --network none --ipc=host --cpus "$cpus" --memory 6g \
  --user "$(id -u):$(id -g)" --env HOME=/tmp --env CI="${CI:-}" --env VISUAL_WORKERS="${VISUAL_WORKERS:-}" \
  --tmpfs /work/data:mode=1777 \
  --volume "$root/web:/work/web" --volume "$binary:/work/bin/ai-platform:ro" --workdir /work/web \
  "$IMAGE" timeout 1500 node node_modules/@playwright/test/cli.js test ${args[@]+"${args[@]}"} "$@"
