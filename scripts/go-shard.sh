#!/usr/bin/env bash
# go-shard.sh <i>/<n>: reads Go packages from stdin and prints the i-th of n parts (KIN-355). Every package lands in
# exactly one part, a new one too. The weights (seconds under -race on a CI runner) only balance the parts.
set -euo pipefail
[[ "${1:-}" =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]] && [ "${BASH_REMATCH[1]}" -le "${BASH_REMATCH[2]}" ] ||
  { echo "usage: go-shard.sh <i>/<n>, 1 <= i <= n" >&2; exit 2; }
awk '{ w = 5 }
  /\/cmd\/ai-platform$/ { w = 134 }
  /\/internal\/platform\/bootstrap$/ { w = 80 }
  /\/internal\/platform\/db$/ { w = 53 }
  /\/internal\/(platform\/(backup|messaging)|(workflow|tracker|identity)\/adapters\/(sqlite|httpapi)|runner\/workspace\/adapters)$/ { w = 15 }
  { print w, $0 }' | LC_ALL=C sort -k1,1nr -k2 |
  awk -v i="${BASH_REMATCH[1]}" -v n="${BASH_REMATCH[2]}" '
    { best = 1; for (s = 2; s <= n; s++) if (load[s] < load[best]) best = s
      load[best] += $1; if (best == i) { print $2; out++ } }
    END { if (!out) { print "go-shard.sh: part " i "/" n " is empty" > "/dev/stderr"; exit 1 } }'
