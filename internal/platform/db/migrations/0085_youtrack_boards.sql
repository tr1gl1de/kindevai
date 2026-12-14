-- integrations context (KIN-377): a copy of what a board shows of a linked YouTrack project's issues. No descriptions,
-- comments or attachments. The copy goes with the link (cascade), with the connection and with another token.

-- Who sees the board: the copy holds what the token's user sees, which may be more than a member may see in YouTrack.
-- Links made before this version stay with the Owner until they decide.
ALTER TABLE project_youtrack ADD COLUMN board_access TEXT NOT NULL DEFAULT 'owner' CHECK (board_access IN ('owner', 'members'));

CREATE TABLE youtrack_boards (
  project_id    TEXT PRIMARY KEY REFERENCES project_youtrack(project_id) ON DELETE CASCADE,
  short_name    TEXT NOT NULL,
  columns       TEXT NOT NULL DEFAULT '',           -- JSON: the columns and the field they come from
  columns_at    TEXT,
  cursor        INTEGER NOT NULL DEFAULT 0,         -- issue `updated` (Unix ms) up to which the copy is complete
  pass_skip     INTEGER NOT NULL DEFAULT 0,         -- issues the reading under way has passed
  pass_newest   INTEGER NOT NULL DEFAULT 0,
  ready_at      TEXT,
  synced_at     TEXT,
  reconciled_at TEXT,
  truncated     INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0, 1)),
  checked_at    TEXT,
  problem       TEXT NOT NULL DEFAULT '',
  failures      INTEGER NOT NULL DEFAULT 0,
  retry_at      TEXT,
  version       INTEGER NOT NULL
) STRICT;

CREATE TABLE youtrack_issues (
  project_id     TEXT NOT NULL REFERENCES youtrack_boards(project_id) ON DELETE CASCADE,
  issue_id       TEXT NOT NULL,                     -- readable id, e.g. SHOP-7
  number         INTEGER NOT NULL,
  summary        TEXT NOT NULL,
  summary_fold   TEXT NOT NULL,                     -- in lower case for the search: LIKE folds ASCII only
  state          TEXT NOT NULL,
  priority       TEXT NOT NULL,
  assignee_login TEXT NOT NULL,
  assignee_name  TEXT NOT NULL,
  tags           TEXT NOT NULL,                     -- JSON array of names
  updated        INTEGER NOT NULL,                  -- Unix ms
  resolved       INTEGER NOT NULL CHECK (resolved IN (0, 1)),
  restricted     INTEGER NOT NULL CHECK (restricted IN (0, 1)), -- visible to some people only in YouTrack
  PRIMARY KEY (project_id, issue_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX youtrack_issues_updated ON youtrack_issues(project_id, resolved, updated DESC);
