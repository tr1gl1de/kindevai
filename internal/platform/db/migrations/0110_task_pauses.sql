-- workflow context (KIN-533): a person pauses one task. A pause is a row beside the task, not a state of its FSM: the
-- task keeps its state and worktree, the scheduler hands it nothing while the row exists. Additive.
CREATE TABLE task_pauses (
  task_id   TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  paused_by TEXT,
  paused_at TEXT NOT NULL
) STRICT;
