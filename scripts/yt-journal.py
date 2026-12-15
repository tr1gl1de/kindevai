#!/usr/bin/env python3
# usage: scripts/yt-journal.py <entry-file>
# Inserts an entry into the journal KIN-A-28 right after the `<!-- entries -->` marker. Parallel task agents call this
# at the same time, so the read-modify-write runs under a lock in the shared git dir and is verified afterwards.
import os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from yt_article import update_article

marker = "<!-- entries -->"
entry = open(sys.argv[1]).read().strip()

def edit(content):
    assert marker in content, "marker missing"
    if entry.splitlines()[0] in content:
        return None  # already posted
    return content.replace(marker, marker + "\n\n" + entry, 1)

update_article("KIN-A-28", edit, entry.splitlines()[0])
