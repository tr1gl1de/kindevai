-- workflow context (KIN-398): what a person writes to the agent while the task works. No answer is started: the next work
-- assignment of the task carries the notes in its prompt; the first one that did is recorded (read_step_id, read_fence,
-- read_at). text is untrusted.
CREATE TABLE agent_notes (
  id           TEXT PRIMARY KEY,
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  author       TEXT NOT NULL,
  text         TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  read_step_id TEXT NOT NULL DEFAULT '',
  read_fence   INTEGER NOT NULL DEFAULT 0 CHECK (read_fence >= 0),
  read_at      TEXT
) STRICT;
CREATE INDEX agent_notes_task ON agent_notes(task_id, created_at);
CREATE INDEX agent_notes_author ON agent_notes(author, created_at);
