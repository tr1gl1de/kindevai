#!/usr/bin/env python3
# usage: scripts/yt-journal.py <entry-file>   (run from a repo dir so yt finds .env)
import glob, json, subprocess, sys, os
yt = sorted(glob.glob(os.path.expanduser("~/.claude/plugins/cache/youtrack-plugin/youtrack/*/skills/youtrack/scripts/yt.py")))[-1]
art = json.loads(subprocess.check_output(["python3", yt, "--json", "article", "get", "KIN-A-28"]))
content = art["content"]
marker = "<!-- entries -->"
assert marker in content, "marker missing"
entry = open(sys.argv[1]).read().strip()
content = content.replace(marker, marker + "\n\n" + entry, 1)
subprocess.run(["python3", yt, "article", "update", "KIN-A-28", "--content", "-"], input=content.encode(), check=True)
