"""MkDocs hook of the documentation site (KIN-294): the two kinds of pictures a guide can show.

![What it shows](shot:runner-add)     a screenshot made by `make docs-screenshots`: the light or the dark one follows the
                                      site's theme, the language follows the page; select it to enlarge (assets/zoom.js)
![What it shows](scheme:github-key)   a drawing of a page that is not ours (GitHub, BotFather): docs/site/schemes/<name>.html

A picture that does not exist fails the build, and so does a version written by hand. {{version}} on a page is the latest
release (version_check.py).
"""

import html
import re
import sys
from pathlib import Path

from mkdocs.exceptions import PluginError

HERE = Path(__file__).parent
sys.path.insert(0, str(HERE))
import version_check  # noqa: E402  (next to this file, which mkdocs loads by path)

SCREENS = HERE / "content" / "assets" / "screens"
SCHEMES = HERE / "schemes"
SCALE = 1.5  # deviceScaleFactor of web/e2e/docs/guide.shots.ts
PICTURE = re.compile(r"!\[([^\]]+)\]\((shot|scheme):([a-z0-9-]+)\)")


def webp_size(file: Path) -> tuple[int, int]:
    """Width and height of a lossy WebP, so the page keeps the place of a picture that is still loading."""
    head = file.read_bytes()[:30]
    if head[12:16] != b"VP8 ":
        raise PluginError(f"{file.name}: not a lossy WebP; run make docs-screenshots")
    return tuple(int.from_bytes(head[i : i + 2], "little") & 0x3FFF for i in (26, 28))


def shot(alt: str, key: str, lang: str, page: str) -> str:
    images = []
    for theme in ("light", "dark"):
        file = SCREENS / f"{key}-{theme}-{lang}.webp"
        if not file.exists():
            raise PluginError(f"{page}: no screenshot {file.name}; add it to web/e2e/docs/guide.ts and run make docs-screenshots")
        width, height = (round(v / SCALE) for v in webp_size(file))
        images.append(f"![{alt}](assets/screens/{file.name}#only-{theme}){{ width={width} height={height} loading=lazy }}")
    return f"[{images[0]}{images[1]}](assets/screens/{key}-light-{lang}.webp){{ .kv-shot }}"


def scheme(alt: str, key: str, page: str) -> str:
    file = SCHEMES / f"{key}.html"
    if not file.exists():
        raise PluginError(f"{page}: no drawing {file.name} in docs/site/schemes")
    # One line: a blank line or an indent inside a list item would end the HTML block.
    drawing = " ".join(line.strip() for line in file.read_text(encoding="utf-8").splitlines())
    return f'<div class="kv-scheme" role="img" aria-label="{html.escape(alt)}">{drawing}</div>'


def on_config(config):
    found = version_check.hand_written(HERE)
    if found:
        raise PluginError("\n".join(found))
    version, warning = version_check.site_version(version_check.release_tags(HERE), str(config.extra.get("version", "")))
    if warning:
        print(f"WARNING -  {warning}", file=sys.stderr)  # not through mkdocs' logger: --strict would fail on it
    config.extra["version"] = version
    return config


def on_page_markdown(markdown: str, page, config, files) -> str:
    lang = "ru" if page.file.src_uri.endswith(".ru.md") else "en"

    def picture(m: re.Match) -> str:
        alt, kind, key = m.groups()
        return shot(alt, key, lang, page.file.src_uri) if kind == "shot" else scheme(alt, key, page.file.src_uri)

    return PICTURE.sub(picture, markdown).replace(version_check.PLACEHOLDER, str(config.extra["version"]))
