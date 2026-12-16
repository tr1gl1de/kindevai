-- agent settings context (KIN-425): what the runners report of the agent settings an attempt ran with, the newest per
-- project, repository and runner (JSON of the cleaned observation: the repository's settings files and hashes, its
-- lines, the dropped and approved allow lines, the machine's lines; never a file's content), and the Owner's approvals of
-- a repository settings file's widening lines, one per project, repository and file, bound to the file's SHA-256.
CREATE TABLE agent_settings_seen (
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  repository TEXT NOT NULL,
  runner_id  TEXT NOT NULL,
  report     TEXT NOT NULL,
  seen_at    TEXT NOT NULL,
  PRIMARY KEY (project_id, repository, runner_id)
) STRICT;

CREATE INDEX agent_settings_seen_by_time ON agent_settings_seen(project_id, seen_at);

CREATE TABLE agent_settings_approvals (
  project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  repository  TEXT NOT NULL,
  path        TEXT NOT NULL,
  sha256      TEXT NOT NULL CHECK (length(sha256) = 64),
  allow       TEXT NOT NULL, -- JSON array of the approved lines
  approved_by_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  approved_by TEXT NOT NULL,
  approved_at TEXT NOT NULL,
  PRIMARY KEY (project_id, repository, path)
) STRICT;
