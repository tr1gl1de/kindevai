"""The site's version lives in one place, `extra.version` of mkdocs.yml (KIN-642).

Pages write {{version}} and the banner reads config.extra.version. Run by hooks.py on every build; tested by
scripts/docs-version.test.sh. The site describes the dev branch: the latest release plus what is not released yet, so
extra.version may be newer than the latest stable tag (a release being prepared), never older.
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
    try:
        out = subprocess.run(["git", "-C", str(repo), "tag", "--list", "v*"], capture_output=True, text=True, check=True)
    except (OSError, subprocess.CalledProcessError):
        return []
    return out.stdout.split()


def problems(version: str, site: Path, tags: list[str], require_tags: bool) -> list[str]:
    """What is wrong with the version of the site in `site` (the folder of mkdocs.yml); empty: nothing."""
    found = []
    for file in sorted([*site.glob("content/**/*.md"), *site.glob("overrides/**/*.html")]):
        for number, line in enumerate(file.read_text(encoding="utf-8").splitlines(), 1):
            if HAND_WRITTEN.search(line):
                found.append(f"{file.relative_to(site)}:{number}: a version written by hand; use {PLACEHOLDER}")
    if not STABLE.fullmatch(f"v{version}"):
        return [*found, f"extra.version must look like 1.2.3, got {version!r}"]
    releases = [tuple(map(int, m.groups())) for m in map(STABLE.fullmatch, tags) if m]
    if not releases:
        if require_tags:
            found.append("no release tags to compare extra.version with: check out with the tags (fetch-depth: 0)")
    elif tuple(map(int, version.split("."))) < max(releases):
        latest = ".".join(map(str, max(releases)))
        found.append(f"extra.version is {version}, the latest release is {latest}: set it in docs/site/mkdocs.yml")
    return found
