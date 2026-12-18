#!/usr/bin/env bash
# Time tracking for YouTrack tasks. Segments are stored per task in the shared git dir, so every worktree sees them.
#   task-time.sh start KIN-12 dev|test|docs|research   close the open segment (if any) and open a new one of that type
#   task-time.sh stop  KIN-12                          close the open segment
#   task-time.sh pause KIN-12                          close the open segment, remember its type; paused time is not counted
#   task-time.sh resume KIN-12                         open a new segment of the paused type
#   task-time.sh flush KIN-12 ["comment"]              close the open segment, post every unposted segment as a work item
#                                                      (retried; on failure exit 1 and the segments stay unposted)
#   task-time.sh status KIN-12                         segments, totals, and the part not yet posted (what flush will post)
# Env: TASK_TIME_RETRIES (default 3), TASK_TIME_RETRY_SLEEP seconds (default 2), TASK_TIME_REPORT=1 posts the flush
# result as an issue comment through scripts/yt-comment.py (best effort).
set -euo pipefail
YT=${YT_PY:-$(ls -d ~/.claude/plugins/cache/youtrack-plugin/youtrack/*/skills/youtrack/scripts/yt.py 2>/dev/null | tail -1)}
store="$(git rev-parse --path-format=absolute --git-common-dir)/kindevai-time"
mkdir -p "$store"

cmd=${1:?usage: task-time.sh start|stop|pause|resume|flush|status KIN-<n> [type]}
id=${2:?issue id}
[[ "$id" =~ ^KIN-[0-9]+$ ]] || { echo "issue id must look like KIN-12" >&2; exit 1; }
f="$store/$id.tsv"   # columns: type  start_epoch  end_epoch|-  posted(0/1)
touch "$f"
pf="$f.paused"   # type of the paused segment, present only while paused
now=${TASK_TIME_NOW:-$(date +%s)}   # TASK_TIME_NOW: fixed clock for tests

# Every command but status reads and rewrites the segment file, and executors run in parallel on one machine: serialize
# them per task. flock where it exists (Linux), else a mkdir lock (macOS has no flock). Waits up to 300 s.
lockdir="$f.lock.d"
if [ "$cmd" != status ]; then
  if [ -z "${TASK_TIME_NO_FLOCK:-}" ] && command -v flock >/dev/null 2>&1; then   # TASK_TIME_NO_FLOCK: test the macOS path
    exec 9>"$f.lock"; flock -w 300 9 || { echo "$id: could not lock $f.lock" >&2; exit 1; }
  else
    i=0; [ -z "${TASK_TIME_LOCK_TRACE:-}" ] || echo "$$ start $(date +%s.%N)" >>"$TASK_TIME_LOCK_TRACE"
    until mkdir "$lockdir" 2>/dev/null; do
      # a lock is stale only when it is far older than any flush could take (a holder killed with SIGKILL); a pid
      # liveness check would race with a lock just released and retaken
      if [ -n "$(find "$lockdir" -maxdepth 0 -mmin +10 2>/dev/null)" ]; then [ -z "${TASK_TIME_LOCK_TRACE:-}" ] || echo "$$ STALE-RM $(date +%s.%N) $(stat -c %y "$lockdir" 2>&1)" >>"$TASK_TIME_LOCK_TRACE"; rm -rf "$lockdir"; continue; fi
      i=$((i + 1)); [ "$i" -le 3000 ] || { echo "$id: could not lock $lockdir" >&2; exit 1; }
      sleep 0.1
    done
    trap 'rm -rf "$lockdir"; [ -z "${TASK_TIME_LOCK_TRACE:-}" ] || echo "$$ released $(date +%s.%N)" >>"$TASK_TIME_LOCK_TRACE"' EXIT
    [ -z "${TASK_TIME_LOCK_TRACE:-}" ] || echo "$$ acquired $(date +%s.%N) $lockdir" >>"$TASK_TIME_LOCK_TRACE"
  fi
fi

yt_type() { case "$1" in dev) echo "Разработка";; test) echo "Тестирование";; docs) echo "Документирование";;
  research) echo "Исследование";; *) echo "unknown type $1 (dev|test|docs|research)" >&2; exit 1;; esac; }

# YouTrack rejects work item types referenced by name, so resolve the type id from the project settings. A stage maps to
# the project's type of the same name (or its English alias); when the project has no such type, the work item is posted
# without one and YouTrack applies the project default (KIN-470: "work item type 'Исследование' is not found").
post_item() { # id minutes stage-name text
  local types body
  types=$(python3 "$YT" api GET "admin/projects/${1%%-*}/timeTrackingSettings" -P 'fields=workItemTypes(id,name)' 2>/dev/null) || { echo "warning: work item type lookup failed for ${1%%-*} (auth or network?), posting without a type" >&2; types='{}'; }
  body=$(python3 -c '
import json, sys
types, minutes, stage, text, now = sys.argv[1:]
try: have = json.loads(types).get("workItemTypes", [])
except ValueError: have = []
alias = {"Разработка": "development", "Тестирование": "testing", "Документирование": "documentation", "Исследование": "research"}
want = {stage.lower(), alias.get(stage, "").lower()}
item = {"duration": {"minutes": int(minutes)}, "text": text, "date": int(now) * 1000}
for t in have:
    if t["name"].lower() in want:
        item["type"] = {"id": t["id"]}
        break
else:
    if have:
        print("note: no work item type %r in the project, using its default" % stage, file=sys.stderr)
print(json.dumps(item))' "$types" "$2" "$3" "$4" "$now") || return 1
  printf '%s' "$body" | python3 "$YT" api POST "issues/$1/timeTracking/workItems" -D - >/dev/null
}

# rewrite the segment file through a unique temp file (callers hold the lock)
rewrite() { local tmp; tmp=$(mktemp "$f.XXXXXX") && awk "$@" "$f" >"$tmp" && mv "$tmp" "$f"; }
close_open() { rewrite -v t="$now" 'BEGIN{OFS="\t"} $3=="-"{$3=t} {print}'; }
# a segment's stable id is "<type>-<start epoch>"

# post_retry id minutes stage-name text: post_item up to $TASK_TIME_RETRIES times
post_retry() {
  local i=1 max=${TASK_TIME_RETRIES:-3}
  while ! post_item "$@"; do
    [ "$i" -lt "$max" ] || return 1
    echo "warning: posting ${2}m to $1 failed (attempt $i/$max), retrying" >&2
    sleep "${TASK_TIME_RETRY_SLEEP:-2}"; i=$((i + 1))
  done
}

case "$cmd" in
  start)
    type=${3:?type: dev|test|docs|research}; yt_type "$type" >/dev/null
    close_open; rm -f "$pf"; printf '%s\t%s\t-\t0\n' "$type" "$now" >>"$f"; echo "$id: $type started" ;;
  stop) close_open; rm -f "$pf"; echo "$id: stopped" ;;
  pause)
    [ ! -s "$pf" ] || { echo "$id: already paused ($(cat "$pf")), use resume" >&2; exit 1; }
    type=$(awk '$3=="-"{t=$1} END{print t}' "$f")
    [ -n "$type" ] || { echo "$id: nothing running to pause" >&2; exit 1; }
    close_open; printf '%s\n' "$type" >"$pf"; echo "$id: paused $type" ;;
  resume)
    [ -s "$pf" ] || { echo "$id: not paused" >&2; exit 1; }
    type=$(cat "$pf"); close_open; rm -f "$pf"; printf '%s\t%s\t-\t0\n' "$type" "$now" >>"$f"; echo "$id: resumed $type" ;;
  status)
    fmt() { date -d "@$1" '+%F %H:%M' 2>/dev/null || date -r "$1" '+%F %H:%M'; }   # GNU or BSD date
    while read -r ty st en po; do
      e=${en/#-/$now}; m=$(((e - st + 59) / 60))
      printf '%-9s %s  %4d min %s%s\n' "$ty" "$(fmt "$st")" "$m" "$([ "$en" = - ] && echo '(open) ')" "$([ "$po" = 1 ] && echo posted || echo unposted)"
    done <"$f"
    awk -v n="$now" '{e=($3=="-")?n:$3; d=e-$2; m=int((d+59)/60); tot[$1]+=m; all+=m; if(!$4){un[$1]+=d}}
      END{for(k in tot) printf "total %-9s %d min\n",k,tot[k]; printf "total all       %d min\n",all;
          for(k in un){u=int((un[k]+59)/60); printf "unposted %-9s %d min\n",k,u; ua+=u} printf "unposted all       %d min\n",ua}' "$f"
    [ ! -s "$pf" ] || echo "paused: $(cat "$pf") (task-time.sh resume $id)" ;;
  flush)
    close_open; rm -f "$pf"
    secs() { awk '$4==1{s+=$3-$2} END{print s+0}' "$f"; }; mins() { echo $((($1 + 59) / 60)); }
    before=$(secs)
    text=${3:-}; rc=0; summary=""
    # unposted closed segments, one post per type with the minutes rounded up; lines are marked by number after a
    # successful post, so a failure of one type cannot cause a duplicate post or lose another type's segments
    # work items already in YouTrack: a crash between a POST and marking its segments posted must not post them twice,
    # so every work item text carries the ids of its segments, and segments found there are only marked
    have=$(python3 "$YT" api GET "issues/$id/timeTracking/workItems" -P 'fields=text' 2>/dev/null || true)
    for sid in $(awk '$4==0 && $3!="-"{print $1 "-" $2}' "$f"); do
      case "$have" in *"$sid "*|*"$sid]"*) rewrite -v ls="$sid" 'BEGIN{OFS="\t"} $1 "-" $2==ls{$4=1} {print}'; echo "$id: segment $sid already in YouTrack, marked posted";; esac
    done
    for type in $(awk '$4==0 && $3!="-"{print $1}' "$f" | sort -u); do
      ids=$(awk -v ty="$type" '$1==ty && $4==0 && $3!="-"{printf "%s-%s ", $1, $2}' "$f")
      min=$(awk -v ty="$type" '$1==ty && $4==0 && $3!="-"{s+=$3-$2} END{print int((s+59)/60)}' "$f")
      if [ "$min" -gt 0 ]; then
        name=$(yt_type "$type")
        if ! post_retry "$id" "$min" "$name" "${text:+$text }[tt:${ids% }]"; then
          echo "$id: FAILED to post ${min}m $name, segments kept for the next flush" >&2; rc=1; summary="$summary FAILED ${min}m $name;"; continue
        fi
        [ -z "${TASK_TIME_CRASH_AFTER_POST:-}" ] || exit 99   # test hook: die before the segments are marked
        echo "$id: posted ${min}m $name"; summary="$summary posted ${min}m $name;"
      fi
      rewrite -v ls="$ids" 'BEGIN{OFS="\t"; n=split(ls,a," "); for(i=1;i<=n;i++) m[a[i]]=1} ($1 "-" $2) in m{$4=1} {print}'
    done
    if [ "${TASK_TIME_REPORT:-}" = 1 ] && [ -n "$summary" ]; then
      python3 "$(dirname "$0")/yt-comment.py" "$id" "task-time flush:$summary" >/dev/null 2>&1 || echo "warning: flush report comment failed" >&2
    fi
    # summary, so a small last post is not read as the whole time: posted now / previously posted / total
    after=$(secs); tot=$(awk '$3!="-"{s+=$3-$2} END{print s+0}' "$f")
    echo "$id: flush summary: posted now $(mins $((after - before))) min, previously posted $(mins "$before") min, total $(mins "$tot") min$([ "$rc" = 0 ] || echo " (UNPOSTED $(mins $((tot - after))) min, flush failed)")"
    exit "$rc" ;;
  *) echo "unknown command $cmd" >&2; exit 1 ;;
esac
