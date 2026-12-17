-- alerts context (KIN-498): the Telegram messages about an agent's decision request, so that each can be edited once
-- the request closes (answered, expired, cancelled). payload_json is the message as queued (no secrets: text, link
-- buttons, signed option buttons); message_id is Telegram's id once the sender delivered it (0 before). closed_at is set
-- when the request closed and the edit was queued; rows are purged after the retention.
CREATE TABLE telegram_decision_messages (
  message_key  TEXT PRIMARY KEY,
  decision_id  TEXT NOT NULL,
  user_id      TEXT NOT NULL,
  chat_id      INTEGER NOT NULL,
  lang         TEXT NOT NULL DEFAULT '',
  payload_json TEXT NOT NULL,
  message_id   INTEGER NOT NULL DEFAULT 0 CHECK (message_id >= 0),
  created_at   TEXT NOT NULL,
  closed_at    TEXT
) STRICT;
CREATE INDEX telegram_decision_messages_decision ON telegram_decision_messages(decision_id);
CREATE INDEX telegram_decision_messages_open ON telegram_decision_messages(created_at) WHERE closed_at IS NULL;
CREATE INDEX telegram_decision_messages_created ON telegram_decision_messages(created_at);
