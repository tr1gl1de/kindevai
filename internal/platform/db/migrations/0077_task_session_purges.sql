-- workflow context (KIN-239): which finished tasks had their runners told to remove the task's CLI sessions, and at
-- which version of the task: one retried and finished again has a newer version and is purged again.
CREATE TABLE task_session_purges (
  task_id      TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  task_version INTEGER NOT NULL CHECK (task_version >= 1),
  purged_at    TEXT NOT NULL
) STRICT;
