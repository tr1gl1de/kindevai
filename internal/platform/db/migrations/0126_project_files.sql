-- workflow (KIN-699): an artifact belongs to a project and, unless it came from the project's chat, to one of its tasks.
-- A row without task_id is a project file, stored under <data>/artifacts/outputs/<project_id>/<id>; it goes with its
-- project (cascade). Share links stay a matter of a task's artifacts.
-- The new children reference the new parent (renaming it rewrites the reference) and the old child goes before the old
-- parent, so no foreign key has to be switched off.
CREATE TABLE agent_artifacts_new (
  id           TEXT PRIMARY KEY,
  project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  task_id      TEXT REFERENCES tasks(id) ON DELETE CASCADE,
  step_id      TEXT NOT NULL,
  fence        INTEGER NOT NULL CHECK (fence > 0),
  runner_id    TEXT NOT NULL,
  message_id   TEXT REFERENCES plan_discussion_messages(id) ON DELETE SET NULL,
  name         TEXT NOT NULL,
  size         INTEGER NOT NULL CHECK (size > 0),
  sha256       TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('text', 'markdown', 'csv', 'json', 'image', 'pdf', 'office', 'archive', 'binary')),
  content_type TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  UNIQUE (step_id, fence, name)
) STRICT;
INSERT INTO agent_artifacts_new(id, project_id, task_id, step_id, fence, runner_id, message_id, name, size, sha256, kind, content_type, created_at)
  SELECT a.id, t.project_id, a.task_id, a.step_id, a.fence, a.runner_id, a.message_id, a.name, a.size, a.sha256, a.kind, a.content_type, a.created_at
  FROM agent_artifacts a JOIN tasks t ON t.id = a.task_id;

CREATE TABLE artifact_shares_new (
  id               TEXT PRIMARY KEY,
  artifact_id      TEXT NOT NULL REFERENCES agent_artifacts_new(id) ON DELETE CASCADE,
  task_id          TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  token_hash       BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  created_by       TEXT NOT NULL,
  created_by_login TEXT NOT NULL,
  one_time         INTEGER NOT NULL CHECK (one_time IN (0, 1)),
  created_at       TEXT NOT NULL,
  expires_at       TEXT NOT NULL,
  used_at          TEXT,
  uses             INTEGER NOT NULL DEFAULT 0 CHECK (uses >= 0)
) STRICT;
INSERT INTO artifact_shares_new(id, artifact_id, task_id, token_hash, created_by, created_by_login, one_time, created_at, expires_at, used_at, uses)
  SELECT id, artifact_id, task_id, token_hash, created_by, created_by_login, one_time, created_at, expires_at, used_at, uses FROM artifact_shares;

DROP TABLE artifact_shares;
DROP TABLE agent_artifacts;
ALTER TABLE agent_artifacts_new RENAME TO agent_artifacts;
ALTER TABLE artifact_shares_new RENAME TO artifact_shares;

CREATE INDEX agent_artifacts_task ON agent_artifacts(task_id, created_at);
CREATE INDEX agent_artifacts_project ON agent_artifacts(project_id, created_at);
CREATE INDEX agent_artifacts_created ON agent_artifacts(created_at);
CREATE INDEX artifact_shares_artifact ON artifact_shares(artifact_id, expires_at);
CREATE INDEX artifact_shares_expires ON artifact_shares(expires_at);

-- orchestrator: where a chat message came from: '' a person in the panel, 'mcp' an external agent.
ALTER TABLE orchestrator_messages ADD COLUMN origin TEXT NOT NULL DEFAULT '' CHECK (origin IN ('', 'mcp'));
