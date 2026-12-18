-- migrate: foreign-keys-off
-- workflow context (KIN-459): a person stops a waiting or running answer of the plan discussion; the message ends
-- CANCELLED. SQLite cannot change a CHECK in place, so plan_discussion_messages is rebuilt (12-step procedure, foreign
-- keys off for this migration so the attachments and artifacts pointing here keep their rows; indexes recreated).
CREATE TABLE plan_discussion_messages_new (
  id            TEXT PRIMARY KEY,
  task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  role          TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'system')),
  author        TEXT NOT NULL,
  plan_revision INTEGER NOT NULL CHECK (plan_revision >= 0),
  text          TEXT NOT NULL,
  status        TEXT NOT NULL CHECK (status IN ('PENDING', 'DELIVERED', 'ANSWERED', 'FAILED', 'CANCELLED')),
  reason        TEXT NOT NULL DEFAULT '',
  notice        TEXT NOT NULL DEFAULT '',
  revision      INTEGER NOT NULL DEFAULT 0 CHECK (revision >= 0),
  reply_to      TEXT NOT NULL DEFAULT '',
  run_id        TEXT NOT NULL DEFAULT '',
  agent         TEXT NOT NULL DEFAULT '',
  model         TEXT NOT NULL DEFAULT '',
  usage_json    TEXT NOT NULL DEFAULT '{}',
  work_ms       INTEGER NOT NULL DEFAULT 0 CHECK (work_ms >= 0),
  delivered_at  TEXT,
  sent_at       TEXT,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  version       INTEGER NOT NULL CHECK (version >= 1),
  details_json  TEXT NOT NULL DEFAULT '{}',
  request_key   TEXT
) STRICT;
INSERT INTO plan_discussion_messages_new(id, task_id, role, author, plan_revision, text, status, reason, notice, revision,
    reply_to, run_id, agent, model, usage_json, work_ms, delivered_at, sent_at, created_at, updated_at, version,
    details_json, request_key)
  SELECT id, task_id, role, author, plan_revision, text, status, reason, notice, revision,
    reply_to, run_id, agent, model, usage_json, work_ms, delivered_at, sent_at, created_at, updated_at, version,
    details_json, request_key FROM plan_discussion_messages;
DROP TABLE plan_discussion_messages;
ALTER TABLE plan_discussion_messages_new RENAME TO plan_discussion_messages;
CREATE INDEX plan_discussion_messages_task ON plan_discussion_messages(task_id, created_at);
CREATE INDEX plan_discussion_messages_sent ON plan_discussion_messages(author, sent_at) WHERE role = 'user';
CREATE UNIQUE INDEX plan_discussion_one_answer ON plan_discussion_messages(run_id) WHERE role = 'assistant';
CREATE UNIQUE INDEX plan_discussion_messages_request_key ON plan_discussion_messages(task_id, author, request_key)
  WHERE request_key IS NOT NULL;
