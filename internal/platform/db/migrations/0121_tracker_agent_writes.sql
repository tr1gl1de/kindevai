-- KIN-649: tasks and comments agents were asked to add to a tracker: the same request adds nothing twice, and its
-- outcome is kept. No texts are stored here.
CREATE TABLE tracker_agent_writes (
  key         TEXT PRIMARY KEY,
  write_key   TEXT NOT NULL UNIQUE,
  kind        TEXT NOT NULL CHECK (kind IN ('create', 'comment')),
  project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  actor_id    TEXT NOT NULL,
  actor_login TEXT NOT NULL,
  issue_id    TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL CHECK (status IN ('queued', 'applied', 'refused')),
  reason      TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE INDEX tracker_agent_writes_project ON tracker_agent_writes(project_id);
