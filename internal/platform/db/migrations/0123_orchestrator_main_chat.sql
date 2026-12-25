-- orchestrator (KIN-652): a conversation is a project's chat or one person's own over all of their projects (the main
-- chat). Such a row has owner_id and no project of its own; `chat` is the conversation's key either way ("user:<id>" for a
-- person's). An action of the main chat names the project it acts in, once that is known. `projects` (assistant replies of
-- the main chat) lists the projects whose data the answer was written from: it is shown only while the owner may manage
-- all of them. The history goes with the account.
-- The children reference the new sessions table (renaming it rewrites the reference), and the old children go before the
-- old parent, so no foreign key has to be switched off.
CREATE TABLE orchestrator_sessions_new (
  id         TEXT PRIMARY KEY,
  project_id TEXT UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
  user_id    TEXT UNIQUE REFERENCES users(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  CHECK ((project_id IS NULL) <> (user_id IS NULL))
) STRICT;
INSERT INTO orchestrator_sessions_new(id, project_id, created_at) SELECT id, project_id, created_at FROM orchestrator_sessions;

CREATE TABLE orchestrator_messages_new (
  seq           INTEGER PRIMARY KEY AUTOINCREMENT,
  id            TEXT NOT NULL UNIQUE,
  session_id    TEXT NOT NULL REFERENCES orchestrator_sessions_new(id) ON DELETE CASCADE,
  project_id    TEXT REFERENCES projects(id) ON DELETE CASCADE,
  owner_id      TEXT REFERENCES users(id) ON DELETE CASCADE,
  chat          TEXT GENERATED ALWAYS AS (CASE WHEN owner_id IS NULL THEN project_id ELSE 'user:' || owner_id END) STORED,
  role          TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
  author_id     TEXT NOT NULL DEFAULT '',
  text          TEXT NOT NULL,
  idem_key      TEXT,
  created_at    TEXT NOT NULL,
  answers_up_to INTEGER NOT NULL DEFAULT 0,
  code          TEXT NOT NULL DEFAULT '',
  params        TEXT NOT NULL DEFAULT '',
  request_key   TEXT,
  projects      TEXT NOT NULL DEFAULT '',
  CHECK ((project_id IS NULL) <> (owner_id IS NULL))
) STRICT;
INSERT INTO orchestrator_messages_new(seq, id, session_id, project_id, role, author_id, text, idem_key, created_at, answers_up_to, code, params, request_key)
  SELECT seq, id, session_id, project_id, role, author_id, text, idem_key, created_at, answers_up_to, code, params, request_key FROM orchestrator_messages;

CREATE TABLE orchestrator_actions_new (
  seq          INTEGER PRIMARY KEY AUTOINCREMENT,
  id           TEXT NOT NULL UNIQUE,
  session_id   TEXT NOT NULL REFERENCES orchestrator_sessions_new(id) ON DELETE CASCADE,
  project_id   TEXT REFERENCES projects(id) ON DELETE CASCADE,
  owner_id     TEXT REFERENCES users(id) ON DELETE CASCADE,
  chat         TEXT GENERATED ALWAYS AS (CASE WHEN owner_id IS NULL THEN project_id ELSE 'user:' || owner_id END) STORED,
  message_id   TEXT NOT NULL DEFAULT '',
  type         TEXT NOT NULL,
  status       TEXT NOT NULL CHECK (status IN ('rejected', 'accepted', 'applied', 'failed', 'pending_confirmation', 'dismissed')),
  reason       TEXT NOT NULL DEFAULT '',
  payload_hash TEXT NOT NULL,
  payload      TEXT NOT NULL,
  actor_id     TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  result       TEXT NOT NULL DEFAULT '',
  task_id      TEXT NOT NULL DEFAULT '',
  confirmed_by TEXT NOT NULL DEFAULT '',
  confirmed_at TEXT NOT NULL DEFAULT '',
  CHECK (project_id IS NOT NULL OR owner_id IS NOT NULL)
) STRICT;
INSERT INTO orchestrator_actions_new(seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at,
    result, task_id, confirmed_by, confirmed_at)
  SELECT seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at,
    result, task_id, confirmed_by, confirmed_at FROM orchestrator_actions;

-- A cursor is never used again: the counters go over too (retention may have removed the newest rows).
DELETE FROM sqlite_sequence WHERE name IN ('orchestrator_messages_new', 'orchestrator_actions_new');
INSERT INTO sqlite_sequence(name, seq)
  SELECT name || '_new', seq FROM sqlite_sequence WHERE name IN ('orchestrator_messages', 'orchestrator_actions');

DROP TABLE orchestrator_actions;
DROP TABLE orchestrator_messages;
DROP TABLE orchestrator_sessions;
ALTER TABLE orchestrator_sessions_new RENAME TO orchestrator_sessions;
ALTER TABLE orchestrator_messages_new RENAME TO orchestrator_messages;
ALTER TABLE orchestrator_actions_new RENAME TO orchestrator_actions;

CREATE INDEX orchestrator_messages_chat ON orchestrator_messages(chat, seq);
CREATE UNIQUE INDEX orchestrator_messages_idem ON orchestrator_messages(chat, idem_key) WHERE idem_key IS NOT NULL;
CREATE UNIQUE INDEX orchestrator_messages_request_key ON orchestrator_messages(chat, author_id, request_key)
  WHERE request_key IS NOT NULL;
CREATE INDEX orchestrator_actions_chat ON orchestrator_actions(chat, seq);
CREATE INDEX orchestrator_actions_held ON orchestrator_actions(created_at) WHERE status = 'pending_confirmation';
CREATE INDEX orchestrator_actions_accepted ON orchestrator_actions(seq) WHERE status = 'accepted';
