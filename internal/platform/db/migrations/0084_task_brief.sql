-- workflow context (KIN-368): what a person asks for when they create a task. The text never changes after that; a task
-- with a card on the built-in board keeps its text and its files on the card instead.
ALTER TABLE tasks ADD COLUMN description TEXT NOT NULL DEFAULT '';
-- A file of the task itself, not of a chat message: the same table, so the quota, the limits, the retention and the leak
-- guard are the same ones. Such a row has no message_id and is no draft.
ALTER TABLE plan_discussion_attachments ADD COLUMN task_file INTEGER NOT NULL DEFAULT 0 CHECK (task_file IN (0, 1));
CREATE INDEX plan_discussion_attachments_of_task ON plan_discussion_attachments(task_id, created_at) WHERE task_file = 1;
-- The ids of the files the planner was given (JSON array): the implementers of its plan get the same ones.
ALTER TABLE planning_runs ADD COLUMN files_json TEXT NOT NULL DEFAULT '[]';
