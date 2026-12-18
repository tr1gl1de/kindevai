-- orchestrator (KIN-539): actions the model asked for that wait for the owner's confirmation (and may be dismissed), the
-- outcome text of an executed action, and the chat position every assistant reply answers up to (what is still unanswered
-- survives a restart).
ALTER TABLE orchestrator_messages ADD COLUMN answers_up_to INTEGER NOT NULL DEFAULT 0;
-- Messages that were replied to before this column existed count as answered by the newest reply.
UPDATE orchestrator_messages SET answers_up_to = seq WHERE role = 'assistant';

CREATE TABLE orchestrator_actions_new (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  id           TEXT NOT NULL UNIQUE,
  session_id   TEXT NOT NULL REFERENCES orchestrator_sessions(id) ON DELETE CASCADE,
  project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  message_id   TEXT NOT NULL DEFAULT '',
  type         TEXT NOT NULL,
  status       TEXT NOT NULL CHECK (status IN ('rejected', 'accepted', 'applied', 'failed', 'pending_confirmation', 'dismissed')),
  reason       TEXT NOT NULL DEFAULT '',
  payload_hash TEXT NOT NULL,
  payload      TEXT NOT NULL,
  actor_id     TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  result       TEXT NOT NULL DEFAULT ''
) STRICT;
INSERT INTO orchestrator_actions_new(seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at)
  SELECT seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at FROM orchestrator_actions;
DROP TABLE orchestrator_actions;
ALTER TABLE orchestrator_actions_new RENAME TO orchestrator_actions;
CREATE INDEX orchestrator_actions_project ON orchestrator_actions(project_id, seq);
