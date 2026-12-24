"""The version of the documentation site (KIN-642): pages write {{version}}, the banner reads config.extra.version.

It is the latest stable release tag of the repository, found at build time, so a release needs no edit of the site
(release.yml rebuilds it). Without tags (a shallow clone, a fork) extra.version of mkdocs.yml stands in. No page may
write the version it describes by hand. Run by hooks.py on every build; tested by scripts/docs-version.test.sh.
"""

import re
import subprocess
from pathlib import Path

PLACEHOLDER = "{{version}}"
STABLE = re.compile(r"v(\d+)\.(\d+)\.(\d+)")
# A version written by hand right where the site says what it describes, or what the latest release is.
HAND_WRITTEN = re.compile(
    r"(This (guide|site) describes|Здесь описана|Сайт описывает|Инструкция описывает|latest release|последний релиз)"
    r"[,:]?\s*\**v?\d+\.\d+"
)


def release_tags(repo: Path) -> list[str]:
    # Every tag, not `git describe`: release tags sit on main's merge commits, which dev does not reach.
    try:
        out = subprocess.run(["git", "-C", str(repo), "tag", "--list", "v*"], capture_output=True, text=True, check=True)
    except (OSError, subprocess.CalledProcessError):
        return []
    return out.stdout.split()


def site_version(tags: list[str], fallback: str) -> tuple[str, str]:
    """The version to show and, when the fallback stands in for a tag, a warning saying so."""
    releases = [tuple(map(int, m.groups())) for m in map(STABLE.fullmatch, tags) if m]
    if releases:
        return ".".join(map(str, max(releases))), ""
    return fallback, f"no release tags in this checkout: the site says v{fallback}, extra.version of mkdocs.yml"


def hand_written(site: Path) -> list[str]:
    """The places in `site` (the folder of mkdocs.yml) that write the version by hand; empty: none."""
    found = []
    for file in sorted([*site.glob("content/**/*.md"), *site.glob("overrides/**/*.html")]):
        for number, line in enumerate(file.read_text(encoding="utf-8").splitlines(), 1):
            if HAND_WRITTEN.search(line):
                found.append(f"{file.relative_to(site)}:{number}: a version written by hand; use {PLACEHOLDER}")
    return found
