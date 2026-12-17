#!/usr/bin/env bash
# Time tracking for YouTrack tasks. Segments are stored per task in the shared git dir, so every worktree sees them.
#   task-time.sh start KIN-12 dev|test|docs|research   close the open segment (if any) and open a new one of that type
#   task-time.sh stop  KIN-12                          close the open segment
#   task-time.sh flush KIN-12 ["comment"]              stop, then post unposted segments to YouTrack as work items
#   task-time.sh status KIN-12                         show segments and totals
set -euo pipefail
YT=${YT_PY:-$(ls -d ~/.claude/plugins/cache/youtrack-plugin/youtrack/*/skills/youtrack/scripts/yt.py 2>/dev/null | tail -1)}
store="$(git rev-parse --path-format=absolute --git-common-dir)/kindevai-time"
mkdir -p "$store"

cmd=${1:?usage: task-time.sh start|stop|flush|status KIN-<n> [type]}
id=${2:?issue id}
[[ "$id" =~ ^KIN-[0-9]+$ ]] || { echo "issue id must look like KIN-12" >&2; exit 1; }
f="$store/$id.tsv"   # columns: type  start_epoch  end_epoch|-  posted(0/1)
touch "$f"
now=$(date +%s)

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

close_open() { awk -v t="$now" 'BEGIN{OFS="\t"} $3=="-"{$3=t} {print}' "$f" >"$f.tmp" && mv "$f.tmp" "$f"; }

case "$cmd" in
  start)
    type=${3:?type: dev|test|docs|research}; yt_type "$type" >/dev/null
    close_open; printf '%s\t%s\t-\t0\n' "$type" "$now" >>"$f"; echo "$id: $type started" ;;
  stop) close_open; echo "$id: stopped" ;;
  status)
    awk -v n="$now" '{e=($3=="-")?n:$3; m=int((e-$2+59)/60); tot[$1]+=m; all+=m;
      printf "%-9s %s  %4d min %s%s\n",$1,strftime("%F %H:%M",$2),m,($3=="-")?"(open) ":"",($4)?"posted":""}
      END{for(k in tot) printf "total %-9s %d min\n",k,tot[k]; printf "total all       %d min\n",all}' "$f" ;;
  flush)
    close_open
    text=${3:-}
    # aggregate unposted closed segments by type, round each type up to whole minutes
    awk '$4==0 && $3!="-"{s[$1]+=$3-$2} END{for(k in s) print k, int((s[k]+59)/60)}' "$f" | while read -r type min; do
      [ "$min" -gt 0 ] || continue
      name=$(yt_type "$type")
      post_item "$id" "$min" "$name" "$text"
      # mark this type as posted right away, so a later failure of another type cannot cause a duplicate post
      awk -v ty="$type" 'BEGIN{OFS="\t"} $1==ty && $3!="-"{$4=1} {print}' "$f" >"$f.tmp" && mv "$f.tmp" "$f"
      echo "$id: posted ${min}m $(yt_type "$type")"
    done
    ;;
  *) echo "unknown command $cmd" >&2; exit 1 ;;
esac
