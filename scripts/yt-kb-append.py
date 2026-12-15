#!/usr/bin/env python3
# usage: scripts/yt-kb-append.py <article-id> <section-file>; appends the section unless its first line is already present
import glob, json, subprocess, sys, os
yt = sorted(glob.glob(os.path.expanduser("~/.claude/plugins/cache/youtrack-plugin/youtrack/*/skills/youtrack/scripts/yt.py")))[-1]
aid, sec = sys.argv[1], open(sys.argv[2]).read().strip()
content = json.loads(subprocess.check_output(["python3", yt, "--json", "article", "get", aid]))["content"]
if sec.splitlines()[0] in content:
    sys.exit(f"{aid}: section already present")
subprocess.run(["python3", yt, "article", "update", aid, "--content", "-"], input=(content.rstrip() + "\n\n" + sec + "\n").encode(), check=True)
