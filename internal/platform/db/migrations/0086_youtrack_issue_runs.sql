-- workflow context (KIN-379): "Run the agent" on a YouTrack issue.
-- The AI CLI the person chose for the task: routing takes it first where the project allows it. '': no choice.
ALTER TABLE tasks ADD COLUMN agent TEXT NOT NULL DEFAULT '';
-- A completed or cancelled task lets go of its issue when the issue is run again: the new task takes it, the old one still
-- names it. An issue has one task that holds it, as before.
ALTER TABLE tasks ADD COLUMN issue_released INTEGER NOT NULL DEFAULT 0 CHECK (issue_released IN (0, 1));
DROP INDEX tasks_youtrack_issue;
CREATE UNIQUE INDEX tasks_youtrack_issue ON tasks(project_id, youtrack_issue) WHERE youtrack_issue IS NOT NULL AND issue_released = 0;
