-- Agent autonomy (KIN-291): what the Owner lets the platform do without asking. No row means "ask", so every existing
-- project behaves as before. repository '' is the project's setting, otherwise the lower-cased full name.
CREATE TABLE agent_autonomy (
  project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  repository       TEXT NOT NULL,
  start            INTEGER NOT NULL CHECK (start IN (0, 1)),
  merge            INTEGER NOT NULL CHECK (merge IN (0, 1)),
  merge_without_ci INTEGER NOT NULL CHECK (merge_without_ci IN (0, 1)),
  set_by_id        TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by           TEXT NOT NULL,                                          -- login at that time
  set_at           TEXT NOT NULL,
  PRIMARY KEY (project_id, repository)
) STRICT;

-- A row pauses the project's automatic starts and merges.
CREATE TABLE agent_autonomy_pauses (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  set_by_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by     TEXT NOT NULL,
  set_at     TEXT NOT NULL
) STRICT;

-- A row makes the task ask the Owner whatever its project allows.
CREATE TABLE agent_autonomy_tasks (
  task_id   TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  set_by_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by    TEXT NOT NULL,
  set_at    TEXT NOT NULL
) STRICT;

-- What ran without asking, with the setting that allowed it.
CREATE TABLE agent_autonomy_actions (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  plan_revision INTEGER NOT NULL CHECK (plan_revision >= 1),
  action        TEXT NOT NULL,                                             -- start | merge | merge_without_ci
  repository    TEXT NOT NULL DEFAULT '',
  head_sha      TEXT NOT NULL DEFAULT '',
  enabled_by    TEXT NOT NULL,
  enabled_at    TEXT NOT NULL,
  at            TEXT NOT NULL,
  UNIQUE (task_id, plan_revision, action, repository, head_sha)
) STRICT;

-- Whether GitHub says the repository is public; NULL until it was read.
ALTER TABLE project_repositories ADD COLUMN gh_public INTEGER CHECK (gh_public IN (0, 1));

-- The CI waiver of ci_waived_head comes from the project's setting rather than from the Owner for this head.
ALTER TABLE change_set_artifacts ADD COLUMN ci_waived_by_policy INTEGER NOT NULL DEFAULT 0 CHECK (ci_waived_by_policy IN (0, 1));
