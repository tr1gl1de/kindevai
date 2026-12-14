-- alerts context (KIN-144): task lifecycle notifications. A row is one event for one recipient: pending until its
-- user+task group's 60 s window ends, then sent in one grouped Telegram message (message_key), folded into the next
-- digest when the user's rate cap is reached, or dropped when the recipient no longer wants or may see it. key makes
-- a redelivered event a no-op. Sent and dropped rows are purged after a day.
CREATE TABLE task_notices (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  key         TEXT NOT NULL UNIQUE,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  task_id     TEXT NOT NULL,
  project_id  TEXT NOT NULL,
  title       TEXT NOT NULL,
  event_json  TEXT NOT NULL,
  state       TEXT NOT NULL CHECK (state IN ('pending', 'folded', 'sent', 'dropped')),
  message_key TEXT,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
) STRICT;
CREATE INDEX task_notices_open ON task_notices(state, id) WHERE state IN ('pending', 'folded');
CREATE INDEX task_notices_sent ON task_notices(user_id, updated_at) WHERE state = 'sent';
CREATE INDEX task_notices_done ON task_notices(updated_at) WHERE state IN ('sent', 'dropped');

-- Per-project mute of a user's task notifications (KIN-144): a JSON array of project ids.
ALTER TABLE notification_preferences ADD COLUMN muted_projects_json TEXT NOT NULL DEFAULT '[]';
