#!/usr/bin/env python3
# usage: scripts/yt-comment.py KIN-<n> <text | - | @file>
# Posts a comment to a YouTrack issue: the text is the argument, `-` reads stdin, `@path` reads a file. Credentials come
# from the process environment (YOUTRACK_URL, YOUTRACK_TOKEN), else from the repo .env of the main checkout, else from
# ~/.config/youtrack/.env, as for the youtrack plugin (URL and token always from the same source); the token is never
# printed. The URL must be https:// (plain http only for localhost), redirects are refused, so the token cannot leak.
# `@path` only reads files inside the repo or the system temp dir (scratch folders), never .env*, *.pem, *.key, or
# anything under .ssh/.config. Exit code is non-zero on any error.
# It talks to the REST API itself (stdlib only), so it works without the plugin, e.g. where `gh api` is blocked.
import json, os, re, subprocess, sys, tempfile, urllib.error, urllib.parse, urllib.request

KEYS = ("YOUTRACK_URL", "YOUTRACK_TOKEN")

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
    # the first source that has both values wins: an env URL is never paired with a token from a file
    sources = [{k: os.environ.get(k, "") for k in KEYS}] + [parse_env(p) for p in env_files()]
    for src in sources:
        if all(src.get(k) for k in KEYS):
            url, token = src["YOUTRACK_URL"].rstrip("/"), src["YOUTRACK_TOKEN"]
            break
    else:
        die("YOUTRACK_URL and YOUTRACK_TOKEN must both be set in one place (environment, repo .env or ~/.config/youtrack/.env)", 2)
    url = url[:-4] if url.endswith("/api") else url
    host = urllib.parse.urlsplit(url).hostname or ""
    if not (url.startswith("https://") or (url.startswith("http://") and host in ("127.0.0.1", "localhost", "::1"))):
        die("YOUTRACK_URL must start with https:// (plain http is allowed for localhost only)", 2)
    return url, token

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None  # the Bearer token must go to the configured host only

def read_arg(arg):
    if arg == "-":
        return sys.stdin.buffer.read().decode("utf-8")
    if not arg.startswith("@"):
        return arg
    path = os.path.realpath(arg[1:])
    parts = path.split(os.sep)
    name = os.path.basename(path)
    if name.startswith(".env") or name.endswith((".pem", ".key")) or ".ssh" in parts or ".config" in parts:
        die(f"refusing to read {name}: secrets and config files cannot be posted", 2)
    allowed = [os.path.realpath(tempfile.gettempdir())]
    try:
        allowed.append(subprocess.check_output(["git", "rev-parse", "--show-toplevel"], text=True,
                                               stderr=subprocess.DEVNULL).strip())
    except (subprocess.CalledProcessError, FileNotFoundError):
        pass
    if not any(path == a or path.startswith(os.path.realpath(a) + os.sep) for a in allowed):
        die("@file must be inside the repo or the temp/scratch folder", 2)
    with open(path, encoding="utf-8") as f:
        return f.read()

def main():
    if len(sys.argv) != 3:
        die("usage: yt-comment.py KIN-<n> <text | - | @file>", 2)
    issue, arg = sys.argv[1:]
    if not re.fullmatch(r"[A-Z][A-Z0-9]*-\d+", issue):
        die(f"issue id must look like KIN-12, got {issue!r}", 2)
    try:
        text = read_arg(arg)
    except OSError as e:
        die(f"cannot read {arg[1:]}: {e.strerror}", 2)
    except ValueError:
        die("input is not valid UTF-8 text", 2)
    text = text.strip()
    if not text:
        die("empty comment", 2)
    base, token = config()
    req = urllib.request.Request(f"{base}/api/issues/{issue}/comments?fields=id", method="POST",
                                 data=json.dumps({"text": text}).encode(),
                                 headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json",
                                          "Accept": "application/json"})
    try:
        with urllib.request.build_opener(NoRedirect).open(req, timeout=30) as resp:
            data = json.load(resp)
        cid = data.get("id", "?") if isinstance(data, dict) else "?"
    except urllib.error.HTTPError as e:
        die(f"{issue}: YouTrack answered HTTP {e.code}" + (" (no such issue?)" if e.code == 404 else " (redirects are refused)" if 300 <= e.code < 400 else ""))
    except (urllib.error.URLError, OSError, ValueError) as e:  # ValueError: bad JSON
        die(f"{issue}: request failed: {getattr(e, 'reason', e)}")
    print(f"{issue}: comment {cid} added")

main()
