-- tracker context (KIN-240, epic KIN-237; RFC KB KIN-A-34 §3.3–3.5, §8): the local kanban tracker. Additive: new
-- tables only. A project has exactly one tracker provider (owner decision §12-2); its settings row carries the
-- issue key prefix and the counter of issue numbers. Columns are ordered by position and typed by category (the
-- workflow state map and the blockers read model work on the category); issues are ordered inside a column by a
-- lexicographic rank, so a move rewrites one row. A card's column must belong to the card's project.
CREATE TABLE tracker_settings (
  project_id         TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  provider           TEXT NOT NULL CHECK (provider IN ('local', 'youtrack')),
  key                TEXT NOT NULL UNIQUE
                     CHECK (length(key) BETWEEN 2 AND 10 AND key GLOB '[A-Z]*' AND NOT key GLOB '*[^A-Z0-9]*'),
  next_seq           INTEGER NOT NULL DEFAULT 1 CHECK (next_seq >= 1),
  board_version      INTEGER NOT NULL DEFAULT 1 CHECK (board_version >= 1),
  auto_run_column_id TEXT REFERENCES tracker_columns(id) ON DELETE SET NULL,
  state_map          TEXT NOT NULL DEFAULT '{}', -- JSON: workflow task state -> column category overrides
  updated_at         TEXT NOT NULL
) STRICT;

CREATE TABLE tracker_columns (
  id         TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 40),
  position   INTEGER NOT NULL CHECK (position >= 0),
  category   TEXT NOT NULL CHECK (category IN ('backlog', 'todo', 'in_progress', 'review', 'blocked', 'done')),
  wip_limit  INTEGER CHECK (wip_limit IS NULL OR wip_limit >= 1),
  created_at TEXT NOT NULL,
  UNIQUE (project_id, id)
) STRICT;
CREATE INDEX tracker_columns_project ON tracker_columns(project_id, position);

CREATE TABLE tracker_issues (
  id               TEXT PRIMARY KEY,
  project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  number           INTEGER NOT NULL CHECK (number >= 1),
  column_id        TEXT NOT NULL,
  rank             TEXT NOT NULL CHECK (length(rank) BETWEEN 1 AND 64),
  title            TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
  description      TEXT NOT NULL DEFAULT '' CHECK (length(CAST(description AS BLOB)) <= 65536),
  priority         TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('critical', 'high', 'normal', 'low')),
  assignee         TEXT NOT NULL DEFAULT '' CHECK (assignee IN ('', 'agent') OR assignee GLOB 'user:?*'),
  estimate_minutes INTEGER CHECK (estimate_minutes IS NULL OR estimate_minutes >= 0),
  blocked_note     TEXT NOT NULL DEFAULT '',
  created_by       TEXT REFERENCES users(id) ON DELETE SET NULL,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL,
  version          INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
  UNIQUE (project_id, number),
  FOREIGN KEY (project_id, column_id) REFERENCES tracker_columns(project_id, id)
) STRICT;
CREATE INDEX tracker_issues_board ON tracker_issues(project_id, column_id, rank);
CREATE INDEX tracker_issues_updated ON tracker_issues(project_id, updated_at);
CREATE INDEX tracker_issues_assignee ON tracker_issues(project_id, assignee);

CREATE TABLE tracker_labels (
  id         TEXT PRIMARY KEY,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name       TEXT NOT NULL COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 40),
  color      TEXT NOT NULL CHECK (color GLOB '#[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]'),
  created_at TEXT NOT NULL,
  UNIQUE (project_id, name)
) STRICT;

CREATE TABLE tracker_issue_labels (
  issue_id TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  label_id TEXT NOT NULL REFERENCES tracker_labels(id) ON DELETE CASCADE,
  PRIMARY KEY (issue_id, label_id)
) STRICT;
CREATE INDEX tracker_issue_labels_label ON tracker_issue_labels(label_id);

-- from_issue blocks to_issue (kind blocks) or relates to it (kind relates, stored once with from_issue < to_issue).
CREATE TABLE tracker_links (
  from_issue TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  to_issue   TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('blocks', 'relates')),
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (from_issue, to_issue, kind),
  CHECK (from_issue != to_issue),
  CHECK (kind = 'blocks' OR from_issue < to_issue)
) STRICT;
CREATE INDEX tracker_links_to ON tracker_links(to_issue, kind);

CREATE TABLE tracker_comments (
  id          TEXT PRIMARY KEY,
  issue_id    TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  author_kind TEXT NOT NULL CHECK (author_kind IN ('user', 'agent', 'system')),
  author_id   TEXT NOT NULL DEFAULT '',
  task_id     TEXT REFERENCES tasks(id) ON DELETE SET NULL,
  body        TEXT NOT NULL CHECK (length(CAST(body AS BLOB)) BETWEEN 1 AND 16384),
  created_at  TEXT NOT NULL,
  edited_at   TEXT,
  deleted_at  TEXT
) STRICT;
CREATE INDEX tracker_comments_issue ON tracker_comments(issue_id, created_at);

-- The card's history feed: one row per changed field (append-only).
CREATE TABLE tracker_issue_events (
  id       INTEGER PRIMARY KEY,
  issue_id TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  at       TEXT NOT NULL,
  actor    TEXT NOT NULL DEFAULT '', -- user:<id> | agent | system
  field    TEXT NOT NULL,
  old      TEXT NOT NULL DEFAULT '',
  new      TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX tracker_issue_events_issue ON tracker_issue_events(issue_id, id);

-- Files under the attachfs store (limits and retention as for the plan chat, KIN-229); content_type and kind are
-- sniffed from the bytes, never taken from the client.
CREATE TABLE tracker_attachments (
  id           TEXT PRIMARY KEY,
  issue_id     TEXT NOT NULL REFERENCES tracker_issues(id) ON DELETE CASCADE,
  comment_id   TEXT REFERENCES tracker_comments(id) ON DELETE CASCADE,
  uploaded_by  TEXT NOT NULL,
  name         TEXT NOT NULL,
  size         INTEGER NOT NULL CHECK (size > 0),
  content_type TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('image', 'video', 'text', 'document', 'archive')),
  sha256       TEXT NOT NULL,
  created_at   TEXT NOT NULL
) STRICT;
CREATE INDEX tracker_attachments_issue ON tracker_attachments(issue_id, created_at);
CREATE INDEX tracker_attachments_comment ON tracker_attachments(comment_id) WHERE comment_id IS NOT NULL;
