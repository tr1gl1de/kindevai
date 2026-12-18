#!/usr/bin/env bash
# KIN-313: after `visual.sh update` has re-recorded the baselines, says whether any screen differs from the committed
# ones and, if so, compares those screens again for a report with expected / actual / diff.
#   scripts/visual-report.sh changed   lists the differing screenshots; exit 1 if there are any
#   scripts/visual-report.sh prune     deletes the unchanged committed baselines, so the upload holds only what changed
#                                      (KIN-560: ~200 MB per shard otherwise). Run it before diffs, which restores them
#   scripts/visual-report.sh diffs     puts the committed baselines back and runs the comparison of those screens.
#                                      The re-recorded files are lost: upload or copy them first (CI only)
# A failed comparison costs twice a passed one, so the report stops after MAX_DIFFS (150) screens: a change of the
# header differs on all 800, and its picture is the same on each.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
shots=web/e2e/__screenshots__

# New baselines are untracked. Paths: <shots>/<variant>/<screen>.png
# Deleted ones are not changes: `prune` removes the committed pictures that did not change.
changed=$(git -C "$root" status --porcelain --untracked-files=all -- "$shots" | { grep -v '^.\?D' || true; } | cut -c4-)

case ${1:-} in
  changed)
    [ -n "$changed" ] || { echo "every screen looks like its baseline"; exit 0; }
    echo "$(wc -l <<<"$changed") screenshots differ from the baselines:"
    echo "$changed"
    exit 1
    ;;
  prune)
    # Tracked and not modified = the committed picture; modified and new ones stay.
    comm -23 <(git -C "$root" ls-files -- "$shots" | sort) <(git -C "$root" ls-files -m -- "$shots" | sort) |
      while IFS= read -r f; do rm -f -- "$root/$f"; done
    ;;
  diffs)
    [ -n "$changed" ] || { echo "nothing differs"; exit 0; }
    changed=$(grep '\.png$' <<<"$changed" || true) # not the INCOMPLETE marker of visual.sh
    [ -n "$changed" ] || { echo "no picture differs"; exit 0; }
    screens=$(sed 's|.*/||; s|\.png$||' <<<"$changed" | sort -u | { grep -vx terminal || true; } | tr '\n' ' ')
    variants=$(sed 's|/[^/]*$||; s|.*/||' <<<"$changed" | sort -u | { grep -vx terminal || true; } | tr '\n' ' ')
    git -C "$root" checkout --quiet -- "$shots"
    git -C "$root" clean -fdq -- "$shots"
    # The terminal has its own project; its pictures join the report only when nothing else differs.
    if [ -z "$screens" ]; then screens=terminal variants=; fi
    SCREENS=$screens VARIANTS=$variants exec "$root/scripts/visual.sh" check "--max-failures=${MAX_DIFFS:-150}"
    ;;
  *) echo "usage: scripts/visual-report.sh changed|prune|diffs" >&2; exit 2 ;;
esac
