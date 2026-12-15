-- integrations context (KIN-381): a card somebody moved on the board of a YouTrack project. The copy shows it in its new place at
-- once; the row says that YouTrack has not answered yet, or why it refused. It goes when YouTrack has taken the move.
CREATE TABLE youtrack_moves (
  project_id TEXT NOT NULL REFERENCES youtrack_boards(project_id) ON DELETE CASCADE,
  issue_id   TEXT NOT NULL,
  key        TEXT NOT NULL UNIQUE,                 -- the outbox message's
  from_state TEXT NOT NULL,
  to_state   TEXT NOT NULL,
  refused    TEXT NOT NULL DEFAULT '',             -- why, as a code; '' while it is on its way
  detail     TEXT NOT NULL DEFAULT '',             -- YouTrack's own sentence, one line
  moved_by   TEXT NOT NULL,
  moved_at   TEXT NOT NULL,
  PRIMARY KEY (project_id, issue_id)
) STRICT, WITHOUT ROWID;
