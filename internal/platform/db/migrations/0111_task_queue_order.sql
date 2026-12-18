-- workflow context (KIN-538): a person raises a queued task or pins it to the head of the start order. A row beside the
-- task, like task_pauses: pinned_at orders the pinned tasks first (oldest pin first); raised_since replaces the task's
-- arrival time in the order, so a raised task sits at the front of its priority class. Additive.
CREATE TABLE task_queue_order (
  task_id      TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  pinned_at    TEXT,
  raised_since TEXT
) STRICT;
