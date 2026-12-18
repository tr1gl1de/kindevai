-- orchestrator context (KIN-531): one chat per project, its messages and the decision on every action the model asked
-- for. Messages and actions are ordered by seq (the paging cursor).
CREATE TABLE orchestrator_sessions (
  id         TEXT PRIMARY KEY,
  project_id TEXT NOT NULL UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL
) STRICT;

CREATE TABLE orchestrator_messages (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  id         TEXT NOT NULL UNIQUE,
  session_id TEXT NOT NULL REFERENCES orchestrator_sessions(id) ON DELETE CASCADE,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
  author_id  TEXT NOT NULL DEFAULT '',
  text       TEXT NOT NULL,
  idem_key   TEXT, -- a system post's idempotency key (task/<id>/<kind>/<seq>); NULL for typed messages
  created_at TEXT NOT NULL
) STRICT;
CREATE INDEX orchestrator_messages_project ON orchestrator_messages(project_id, seq);
CREATE UNIQUE INDEX orchestrator_messages_idem ON orchestrator_messages(project_id, idem_key) WHERE idem_key IS NOT NULL;

CREATE TABLE orchestrator_actions (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  id           TEXT NOT NULL UNIQUE,
  session_id   TEXT NOT NULL REFERENCES orchestrator_sessions(id) ON DELETE CASCADE,
  project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  message_id   TEXT NOT NULL DEFAULT '',
  type         TEXT NOT NULL,
  status       TEXT NOT NULL CHECK (status IN ('rejected', 'accepted', 'applied', 'failed')),
  reason       TEXT NOT NULL DEFAULT '',
  payload_hash TEXT NOT NULL,
  payload      TEXT NOT NULL,
  actor_id     TEXT NOT NULL,
  created_at   TEXT NOT NULL
) STRICT;
CREATE INDEX orchestrator_actions_project ON orchestrator_actions(project_id, seq);
