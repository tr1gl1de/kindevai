-- integrations context (KIN-329): whether agents working on a project may read its other repositories. No row means no, so
-- every existing project behaves as before. set_* say who changed it last.
CREATE TABLE project_read_access (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  enabled    INTEGER NOT NULL CHECK (enabled IN (0, 1)),
  set_by_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by     TEXT NOT NULL, -- login at that time
  set_at     TEXT NOT NULL
) STRICT;
