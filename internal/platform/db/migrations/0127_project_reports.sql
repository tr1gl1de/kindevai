-- workflow (KIN-701): a report is a long read-only run over a project's repository that ends in files of the project.
-- queued -> running -> done | failed | stopped; a failed or stopped one may be queued again. runner_id, agent and fence
-- name the assignment that writes it; deadline_at is when a running one is given up. title and brief are untrusted.
CREATE TABLE project_reports (
  id          TEXT PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  created_by  TEXT NOT NULL,
  request_key TEXT,
  title       TEXT NOT NULL,
  brief       TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('queued', 'running', 'done', 'failed', 'stopped')),
  error       TEXT NOT NULL DEFAULT '',
  reason      TEXT NOT NULL DEFAULT '',
  runner_id   TEXT NOT NULL DEFAULT '',
  agent       TEXT NOT NULL DEFAULT '',
  model       TEXT NOT NULL DEFAULT '',
  refused     TEXT NOT NULL DEFAULT '',  -- running: why its last save was refused, unless a later one made up for it
  fence       INTEGER NOT NULL DEFAULT 0 CHECK (fence >= 0),
  usage_json  TEXT NOT NULL DEFAULT '{}',
  created_at  TEXT NOT NULL,
  queued_at   TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  started_at  TEXT,
  deadline_at TEXT,
  ended_at    TEXT,
  version     INTEGER NOT NULL CHECK (version >= 1)
) STRICT;
CREATE UNIQUE INDEX project_reports_request_key ON project_reports(project_id, request_key) WHERE request_key IS NOT NULL;
CREATE INDEX project_reports_project ON project_reports(project_id, created_at);
CREATE INDEX project_reports_active ON project_reports(queued_at) WHERE state IN ('queued', 'running');

-- What a running report saved so far (the panel tool save_document): it becomes project files when the run ends.
CREATE TABLE project_report_documents (
  report_id TEXT NOT NULL REFERENCES project_reports(id) ON DELETE CASCADE,
  name      TEXT NOT NULL,
  content   TEXT NOT NULL,
  PRIMARY KEY (report_id, name)
) STRICT;

-- The limits of a report's run, set with the discussion limits (defaults: 30 minutes, 1M tokens).
ALTER TABLE plan_discussion_settings ADD COLUMN report_timeout_seconds INTEGER NOT NULL DEFAULT 1800;
ALTER TABLE plan_discussion_settings ADD COLUMN report_tokens INTEGER NOT NULL DEFAULT 1000000;
