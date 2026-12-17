#!/usr/bin/env python3
# usage: scripts/yt-comment.py KIN-<n> <text | - | @file>
# Posts a comment to a YouTrack issue: the text is the argument, `-` reads stdin, `@path` reads a file. Credentials come
# from the process environment (YOUTRACK_URL, YOUTRACK_TOKEN), else from the repo .env of the main checkout, else from
# ~/.config/youtrack/.env, as for the youtrack plugin; the token is never printed. Exit code is non-zero on any error.
# It talks to the REST API itself (stdlib only), so it works without the plugin, e.g. where `gh api` is blocked.
import json, os, re, subprocess, sys, urllib.error, urllib.request

def die(msg, code=1):
    print(f"yt-comment: {msg}", file=sys.stderr)
    sys.exit(code)

def env_files():
    try:
        common = subprocess.check_output(["git", "rev-parse", "--path-format=absolute", "--git-common-dir"],
                                         text=True, stderr=subprocess.DEVNULL).strip()
        yield os.path.join(os.path.dirname(common), ".env")
    except (subprocess.CalledProcessError, FileNotFoundError):
        pass
    yield os.path.join(os.environ.get("XDG_CONFIG_HOME", os.path.expanduser("~/.config")), "youtrack", ".env")

def parse_env(path):
    out = {}
    try:
        for line in open(path, encoding="utf-8"):
            m = re.match(r"\s*(?:export\s+)?(\w+)\s*=\s*(.*?)\s*$", line)
            if m and not line.lstrip().startswith("#"):
                out[m[1]] = m[2].strip("'\"")
    except OSError:
        pass
    return out

def config():
    cfg = {k: os.environ.get(k, "") for k in ("YOUTRACK_URL", "YOUTRACK_TOKEN")}
    for path in env_files():
        if all(cfg.values()):
            break
        file = parse_env(path)
        for k in cfg:
            cfg[k] = cfg[k] or file.get(k, "")
    for k, v in cfg.items():
        if not v:
            die(f"{k} is not set (environment, repo .env or ~/.config/youtrack/.env)", 2)
    url = cfg["YOUTRACK_URL"].rstrip("/")
    return (url[:-4] if url.endswith("/api") else url), cfg["YOUTRACK_TOKEN"]

def main():
    if len(sys.argv) != 3:
        die("usage: yt-comment.py KIN-<n> <text | - | @file>", 2)
    issue, arg = sys.argv[1:]
    if not re.fullmatch(r"[A-Z][A-Z0-9]*-\d+", issue):
        die(f"issue id must look like KIN-12, got {issue!r}", 2)
    try:
        text = sys.stdin.read() if arg == "-" else open(arg[1:], encoding="utf-8").read() if arg.startswith("@") else arg
    except OSError as e:
        die(f"cannot read {arg[1:]}: {e.strerror}", 2)
    text = text.strip()
    if not text:
        die("empty comment", 2)
    base, token = config()
    req = urllib.request.Request(f"{base}/api/issues/{issue}/comments?fields=id", method="POST",
                                 data=json.dumps({"text": text}).encode(),
                                 headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json",
                                          "Accept": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            cid = json.load(resp).get("id", "?")
    except urllib.error.HTTPError as e:
        die(f"{issue}: YouTrack answered HTTP {e.code}" + (" (no such issue?)" if e.code == 404 else ""))
    except (urllib.error.URLError, OSError, ValueError) as e:
        die(f"{issue}: request failed: {getattr(e, 'reason', e)}")
    print(f"{issue}: comment {cid} added")

main()
