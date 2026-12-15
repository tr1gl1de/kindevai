"""Locked read-modify-write of a YouTrack KB article for parallel task agents (used by yt-journal.py, yt-kb-append.py)."""
import fcntl, glob, json, os, re, subprocess, sys

def _root():
    common = subprocess.check_output(["git", "rev-parse", "--path-format=absolute", "--git-common-dir"], text=True).strip()
    return common, os.path.dirname(common)

def _yt():
    found = glob.glob(os.path.expanduser("~/.claude/plugins/cache/youtrack-plugin/youtrack/*/skills/youtrack/scripts/yt.py"))
    if not found:
        sys.exit("yt.py not found: install the youtrack plugin")
    ver = lambda p: [int(x) if x.isdigit() else 0 for x in re.split(r"[.-]", p.split("/youtrack/")[1].split("/")[0])]
    return max(found, key=ver)

def update_article(aid, edit, check, attempts=3):
    """edit(content) -> new content, or None if nothing to do; check = text that must be in the article afterwards."""
    common, root = _root()
    yt = _yt()
    run = lambda *a, **kw: subprocess.run(["python3", yt, *a], cwd=root, check=True, **kw)  # yt.py reads .env from root
    get = lambda: json.loads(run("--json", "article", "get", aid, capture_output=True).stdout)["content"]
    with open(os.path.join(common, "kindevai-yt.lock"), "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        for _ in range(attempts):
            new = edit(get())
            if new is None:
                print(f"{aid}: already present")
                return
            run("article", "update", aid, "--content", "-", input=new.encode())
            if check in get():
                print(f"{aid}: updated")
                return
        sys.exit(f"{aid}: update did not stick after {attempts} attempts")
