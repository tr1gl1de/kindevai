#!/usr/bin/env python3
# usage: scripts/yt-kb-append.py <article-id> <section-file>
# Appends a section to a KB article unless its first line is already present (locked and verified, see yt_article.py).
import os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from yt_article import update_article

aid, sec = sys.argv[1], open(sys.argv[2]).read().strip()

def edit(content):
    if sec.splitlines()[0] in content:
        return None
    return content.rstrip() + "\n\n" + sec + "\n"

update_article(aid, edit, sec.splitlines()[0])
