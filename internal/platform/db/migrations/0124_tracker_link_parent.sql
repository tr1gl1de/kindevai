-- tracker context (KIN-687): links of kind parent: from_issue is the parent of to_issue, its subtask. A card has one parent at
-- most; the application refuses cycles. SQLite cannot change a CHECK, so the table is rebuilt with its rows; no other table
-- refers to it.
CREATE TABLE tracker_links_new (
  from_issue TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  to_issue   TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('blocks', 'relates', 'parent')),
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (from_issue, to_issue, kind),
  CHECK (from_issue != to_issue),
  CHECK (kind != 'relates' OR from_issue < to_issue)
) STRICT;
INSERT INTO tracker_links_new(from_issue, to_issue, kind, created_by, created_at)
  SELECT from_issue, to_issue, kind, created_by, created_at FROM tracker_links ORDER BY rowid;
DROP TABLE tracker_links;
ALTER TABLE tracker_links_new RENAME TO tracker_links;
CREATE INDEX tracker_links_to ON tracker_links(to_issue, kind);
CREATE UNIQUE INDEX tracker_links_parent ON tracker_links(to_issue) WHERE kind = 'parent';
