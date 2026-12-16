#!/usr/bin/env bash
# KIN-253: measures the built-in tracker on the MVP's target box (1 vCPU / 1 GB, KB KIN-A-34 §10). The Control Plane
# runs in a container limited with --cpus=1 --memory=1g; a fake YouTrack on this host (scripts/fakeyoutrack) feeds the
# import of CARDS issues into one board and of IMPORT issues into another. Then it runs the agent on RUNS cards (they
# queue: there is no runner) and times the board, the unchanged board (304), a move, the blockers and the queues, REQS
# sequential requests each as the server answers them on loopback. Everything it starts is stopped on exit; without --out
# the working directory is removed too. Run it on an idle machine: it prints the load average.
#
#   scripts/measure-tracker.sh [--cards 2000] [--import 10000] [--runs 200] [--requests 100] [--port <free>] [--out <dir>]
#
# Needs docker, curl, jq and Go. Linux/WSL2 only.
set -euo pipefail

cards=2000 import=10000 runs=200 reqs=100 port=${KINDEV_PORT:-18080} out=""
while [ $# -gt 0 ]; do
  case $1 in
    --cards) cards=$2; shift 2 ;;
    --import) import=$2; shift 2 ;;
    --runs) runs=$2; shift 2 ;;
    --requests) reqs=$2; shift 2 ;;
    --port) port=$2; shift 2 ;;
    --out) out=$2; shift 2 ;;
    -h|--help) sed -n '2,13p' "$0"; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done
for tool in docker curl jq go; do command -v "$tool" >/dev/null || { echo "$tool is required" >&2; exit 1; }; done

root=$(cd "$(dirname "$0")/.." && pwd)
keep=1
[ -n "$out" ] || { out=$(mktemp -d -t kindev-measure.XXXXXX); keep=""; }
mkdir -p "$out/bin" "$out/data"
name=kindev-measure-$$
image=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
base=http://127.0.0.1:$port
yt=127.0.0.1:$((port + 1))
jar=$out/cookies
pids=()

cleanup() {
  for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  docker rm -f "$name" >/dev/null 2>&1 || true
  [ -n "$keep" ] || rm -rf "$out"
}
trap cleanup EXIT

echo "building static binaries…"
(cd "$root" && CGO_ENABLED=0 go build -o "$out/bin/" ./cmd/ai-platform ./scripts/fakeyoutrack)
"$out/bin/fakeyoutrack" -addr "$yt" "BOARD=$cards" "BIG=$import" 2>"$out/youtrack.log" &
pids+=($!)
docker run -d --name "$name" --cpus=1 --memory=1g --user "$(id -u):$(id -g)" --network host \
  -v "$out/bin/ai-platform:/ai-platform:ro" -v "$out/data:/data" \
  "$image" /ai-platform serve --addr "127.0.0.1:$port" --data-dir /data >/dev/null
for _ in $(seq 100); do curl --noproxy '*' -m 2 -fsS "$base/api/health" >/dev/null 2>&1 && break; sleep 0.2; done

stats() { docker stats --no-stream --format '{{.CPUPerc}},{{.MemUsage}}' "$name" 2>/dev/null | sed 's/ \/ .*//'; }
echo "cpu,mem" >"$out/stats.csv"
(while true; do stats >>"$out/stats.csv" || true; sleep 1; done) &
pids+=($!)

api() { # api METHOD PATH [BODY]
  curl --noproxy '*' -m 60 -fsS -b "$jar" -X "$1" -H 'Content-Type: application/json' ${3:+--data "$3"} "$base$2"
}
api POST /api/setup "$(jq -nc --arg t "$(cat "$out/data/secrets/setup-token")" \
  '{token:$t, login:"owner", password:"measure the control plane", platformName:"measure"}')" >/dev/null
curl --noproxy '*' -m 30 -fsS -c "$jar" -H 'Content-Type: application/json' \
  --data '{"login":"owner","password":"measure the control plane"}' "$base/api/auth/login" >/dev/null
# Sensitive actions need a fresh step-up of this session first (KIN-441).
confirm() { api POST /api/auth/step-up "$(jq -nc --arg s "$1" '{method:"password", scope:$s, password:"measure the control plane"}')" >/dev/null; }
confirm integration_secret:youtrack
api PUT /api/integrations/youtrack "$(jq -nc --arg u "http://$yt" '{baseUrl:$u, token:"perm:measure"}')" >/dev/null

# fill KEY: a project on the built-in board with the issues of the YouTrack project KEY; prints its id and the seconds.
fill() {
  local p t start id state n=0
  p=$(api POST /api/projects "$(jq -nc --arg n "$1" '{name:$n, slug:($n|ascii_downcase)}')" | jq -r .id)
  confirm "repository_add:$p"
  api POST "/api/projects/$p/repositories" "$(jq -nc --arg n "$1" '{owner:"acme", name:($n|ascii_downcase)}')" >/dev/null
  api PUT "/api/projects/$p/integrations/youtrack" "$(jq -nc --arg n "$1" '{shortName:$n}')" >/dev/null
  t=$(api GET "/api/projects/$p/tracker")
  api PUT "/api/projects/$p/tracker" "$(jq -c '{version, key, stateMap, provider:"local",
    columns:[.columns[] | {id, name, category}]}' <<<"$t")" >/dev/null
  start=$(date +%s)
  api POST "/api/projects/$p/tracker/import/preview" '{}' >/dev/null
  while state=$(api GET "/api/projects/$p/tracker/import"); [ "$(jq -r .import.state <<<"$state")" = previewing ]; do
    sleep 1; n=$((n + 1)); [ "$n" -lt 600 ] || { echo "the preview of $1 does not end" >&2; return 1; }
  done
  id=$(jq -r .import.id <<<"$state")
  api POST "/api/projects/$p/tracker/import/start" "$(jq -nc --arg i "$id" '{importId:$i}')" >/dev/null
  while state=$(api GET "/api/projects/$p/tracker/import" | jq -r .import.state); [ "$state" = importing ] || [ "$state" = linking ]; do
    sleep 1; n=$((n + 1)); [ "$n" -lt 3600 ] || break
  done
  [ "$state" = completed ] || { echo "import of $1: $state" >&2; return 1; }
  echo "$p $(($(date +%s) - start))"
}
# times LABEL CURL-ARGS…: p50, p95 and the largest of $reqs requests, the status and the body's size.
times() {
  local label=$1; shift
  for _ in $(seq "$reqs"); do
    curl --noproxy '*' -m 60 -s -b "$jar" -o /dev/null -w '%{time_total} %{http_code} %{size_download}\n' "$@"
  done | sort -n | awk -v l="$label" '{t[NR] = $1 * 1000; code = $2; size = $3}
    END {printf "  %-28s p50 %6.1f ms  p95 %6.1f ms  max %6.1f ms  (%s, %d KB)\n", l, t[int((NR+1)/2)], t[int(NR*0.95)], t[NR], code, size/1024}'
}
peak() { # peak FROM-LINE: the peak memory of the samples since
  tail -n +"$1" "$out/stats.csv" | cut -d, -f2 | awk '/GiB/ {v = $0 * 1024} /MiB/ {v = $0 + 0} v > m {m = v} END {printf "%.0f MiB", m}'
}

echo "importing $cards issues into the board…"
read -r board board_s < <(fill BOARD)
echo "running the agent on $runs cards…"
keys=$(api GET "/api/projects/$board/board" | jq -r '[.issues[] | select((.blockedBy // []) | length == 0)] | .['":$runs"'][] | .key')
for k in $keys; do api POST "/api/issues/$k/run" '{}' >/dev/null; done

echo "measuring (load average $(cut -d' ' -f1-3 /proc/loadavg))"
from=$(wc -l <"$out/stats.csv")
{
  times "board" "$base/api/projects/$board/board"
  tag=$(curl --noproxy '*' -s -b "$jar" -o /dev/null -D - "$base/api/projects/$board/board" | tr -d '\r' | awk 'tolower($1) == "etag:" {print $2}')
  times "board, unchanged" -H "If-None-Match: $tag" "$base/api/projects/$board/board"
  times "blockers" "$base/api/blockers?projectId=$board"
  times "queues" "$base/api/agent-queues"
  col=$(api GET "/api/projects/$board/tracker" | jq -r '[.columns[] | select(.category == "review")][0].id')
  movable=$(api GET "/api/projects/$board/board" | jq -r --arg c "$col" '[.issues[] | select(.task == null and .columnId != $c)] | .['":$((reqs < 100 ? reqs : 100))"'][] | "\(.key) \(.version)"')
  while read -r k v; do
    curl --noproxy '*' -m 60 -s -b "$jar" -o /dev/null -w '%{time_total} %{http_code}\n' -H 'Content-Type: application/json' \
      --data "$(jq -nc --arg c "$col" --argjson v "$v" '{columnId:$c, version:$v}')" "$base/api/issues/$k/move"
  done <<<"$movable" | sort -n | awk '{t[NR] = $1 * 1000; if ($2 != 200) bad++}
    END {printf "  %-28s p50 %6.1f ms  p95 %6.1f ms  max %6.1f ms  (%d refused)\n", "move", t[int((NR+1)/2)], t[int(NR*0.95)], t[NR], bad}'
} >"$out/times"
reads=$(peak "$from")

echo "importing $import issues…"
from=$(wc -l <"$out/stats.csv")
read -r big big_s < <(fill BIG)
import_mem=$(peak "$from")
times "board of $import cards" "$base/api/projects/$big/board" >>"$out/times"
start=$(date +%s%N)
docker restart -t 20 "$name" >/dev/null
for _ in $(seq 300); do curl --noproxy '*' -m 2 -fsS "$base/api/health" >/dev/null 2>&1 && break; sleep 0.05; done
restart=$((($(date +%s%N) - start) / 1000000))

printf '%s\n' "Control Plane under --cpus=1 --memory=1g, board of $cards cards, $runs agent tasks, $reqs requests each"
cat "$out/times"
printf '%s\n' \
  "  import of $cards issues:     ${board_s}s; of $import issues: ${big_s}s (peak memory $import_mem)" \
  "  peak memory of the reads:  $reads" \
  "  stop and start:            ${restart} ms (docker included)" \
  "  database directory:        $(du -sh "$out/data/db" | cut -f1)"
[ -z "$keep" ] || echo "kept: $out"
