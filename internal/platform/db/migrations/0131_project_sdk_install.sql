-- projects context: whether the project's runners may install a missing SDK (Go, Node) by themselves for a step that
-- needs it. No row: allowed (the default, for projects from before the setting too). Only the Owner changes it.
CREATE TABLE project_sdk_install (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  enabled    INTEGER NOT NULL CHECK (enabled IN (0, 1)),
  set_by_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by     TEXT NOT NULL DEFAULT '', -- login at that time
  set_at     TEXT NOT NULL DEFAULT ''
) STRICT;
