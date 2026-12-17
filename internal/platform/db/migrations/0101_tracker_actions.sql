-- integrations context (KIN-477): the tracker actions an agent asked for (close, stage, comment on an issue of its
-- project). One row per action and task (key = idempotency key); a rejected action asked for again is checked again.
-- own_issue is the task's own YouTrack issue. A pending action with reason awaiting_merge waits for its commit to reach
-- the integration branch and is checked again by a sweep. The text is the agent's comment (masked, at most 4 KiB); the run's ids are as the Control Plane knows them.
CREATE TABLE tracker_actions (
  key         TEXT PRIMARY KEY,
  task_id     TEXT NOT NULL,
  step_id     TEXT NOT NULL,
  fence       INTEGER NOT NULL,
  runner_id   TEXT NOT NULL,
  project_id  TEXT NOT NULL,
  repository  TEXT NOT NULL,
  own_issue   TEXT NOT NULL,
  kind        TEXT NOT NULL CHECK (kind IN ('close', 'stage', 'comment', 'report', '')),
  position    INTEGER NOT NULL,
  issue_id    TEXT NOT NULL,
  stage       TEXT NOT NULL,
  commit_sha  TEXT NOT NULL,
  text        TEXT NOT NULL,
  status      TEXT NOT NULL CHECK (status IN ('pending', 'applied', 'rejected')),
  reason      TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);
CREATE INDEX tracker_actions_task ON tracker_actions(task_id, created_at);
CREATE INDEX tracker_actions_waiting ON tracker_actions(updated_at) WHERE status = 'pending' AND reason = 'awaiting_merge';
