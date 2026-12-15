-- workflow context (KIN-417): the task chat. Someone with access to a task asks the agent about it in any state; every
-- send of a question is a turn, the durable outbox item a runner's AI CLI answers read-only (KIN-419). A question and
-- its first turn are written in one transaction. text is untrusted.

-- Questions (role user; turn_id the current turn) and answers (role assistant; turn_id the turn that answered, one
-- answer per turn). A question's request_key (KIN-397) is unique per task and author while it counts (24 hours; then
-- the application sets it NULL).
CREATE TABLE task_chat_messages (
  id          TEXT PRIMARY KEY,
  task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  role        TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
  author      TEXT NOT NULL,
  text        TEXT NOT NULL,
  request_key TEXT,
  turn_id     TEXT NOT NULL DEFAULT '',
  reply_to    TEXT NOT NULL DEFAULT '',
  agent       TEXT NOT NULL DEFAULT '',
  model       TEXT NOT NULL DEFAULT '',
  usage_json  TEXT NOT NULL DEFAULT '{}',
  work_ms     INTEGER NOT NULL DEFAULT 0 CHECK (work_ms >= 0),
  created_at  TEXT NOT NULL,
  -- A backstop for the application's bounds: a question at most domain.MaxDiscussionMessageChars characters, an
  -- answer at most domain.MaxAnswerBytes bytes (so as many characters at most).
  CHECK (role = 'user' AND length(text) <= 8000 OR role = 'assistant' AND length(text) <= 24576)
) STRICT;
CREATE INDEX task_chat_messages_task ON task_chat_messages(task_id, created_at);
CREATE UNIQUE INDEX task_chat_messages_request_key ON task_chat_messages(task_id, author, request_key)
  WHERE request_key IS NOT NULL;
CREATE UNIQUE INDEX task_chat_one_answer ON task_chat_messages(turn_id) WHERE role = 'assistant';

-- Turns: QUEUED -> RUNNING -> ANSWERED | FAILED | CANCELLED; a FAILED one is sent again as the question's next turn
-- (number + 1). A task has at most one active turn. runner_id, agent and fence name the assignment that answers it.
CREATE TABLE task_chat_turns (
  id          TEXT PRIMARY KEY,
  task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  message_id  TEXT NOT NULL REFERENCES task_chat_messages(id) ON DELETE CASCADE,
  created_by  TEXT NOT NULL,
  number      INTEGER NOT NULL CHECK (number >= 1),
  state       TEXT NOT NULL CHECK (state IN ('QUEUED', 'RUNNING', 'ANSWERED', 'FAILED', 'CANCELLED')),
  reason      TEXT NOT NULL DEFAULT '',
  runner_id   TEXT NOT NULL DEFAULT '',
  agent       TEXT NOT NULL DEFAULT '',
  fence       INTEGER NOT NULL DEFAULT 0 CHECK (fence >= 0),
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  started_at  TEXT,
  ended_at    TEXT,
  version     INTEGER NOT NULL CHECK (version >= 1),
  UNIQUE (message_id, number)
) STRICT;
CREATE UNIQUE INDEX task_chat_one_active_turn ON task_chat_turns(task_id) WHERE state IN ('QUEUED', 'RUNNING');
CREATE INDEX task_chat_turns_active ON task_chat_turns(state, created_at) WHERE state IN ('QUEUED', 'RUNNING');
CREATE INDEX task_chat_turns_sent ON task_chat_turns(created_by, created_at);

-- The per-answer cap of a chat turn, set with the discussion limits (KIN-417 defaults: 5 minutes, 200k tokens).
ALTER TABLE plan_discussion_settings ADD COLUMN chat_answer_timeout_seconds INTEGER NOT NULL DEFAULT 300;
ALTER TABLE plan_discussion_settings ADD COLUMN chat_answer_tokens INTEGER NOT NULL DEFAULT 200000;
