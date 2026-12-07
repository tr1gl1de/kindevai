-- workflow context (KIN-131): agent artifacts. A row is a file an attempt returned (a plan chat turn or a task
-- step, by its runner channel step id and fence), stored under <data>/artifacts/outputs/<task_id>/<id>. Rows go
-- with their task (cascade); the artifact sweep removes files without a row. kind and content_type are sniffed from
-- the bytes; message_id is the plan chat message a turn answers (NULL for a task step).
CREATE TABLE agent_artifacts (
  id           TEXT PRIMARY KEY,
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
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
CREATE INDEX agent_artifacts_task ON agent_artifacts(task_id, created_at);
CREATE INDEX agent_artifacts_created ON agent_artifacts(created_at);
