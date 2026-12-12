-- tracker context (KIN-240; RFC KB KIN-A-34 §3.5, §5, §8; owner decisions §12-1/2 of 11.12.2026). Additive, no
-- rebuild of tasks:
--  * tasks.local_issue_id links a workflow task to its local card (a card has at most one task);
--  * tasks.blocked_at is when the task became BLOCKED (the blockers read model's "since"); existing BLOCKED tasks
--    take their updated_at;
--  * indexes for the agent queues read model (steps per runner, pinned steps, executions by state).
ALTER TABLE tasks ADD COLUMN local_issue_id TEXT REFERENCES tracker_issues(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX tasks_local_issue ON tasks(local_issue_id) WHERE local_issue_id IS NOT NULL;
ALTER TABLE tasks ADD COLUMN blocked_at TEXT;
UPDATE tasks SET blocked_at = updated_at WHERE state = 'BLOCKED' AND blocked_at IS NULL;

CREATE INDEX workflow_steps_runner_state ON workflow_steps(runner_id, state) WHERE runner_id IS NOT NULL;
CREATE INDEX workflow_steps_pinned ON workflow_steps(pinned_runner) WHERE pinned_runner != '';
CREATE INDEX executions_state ON executions(state, created_at);

-- Data. Every statement below only adds what is missing, so it is safe to run again. Each project gets its
-- tracker settings: provider youtrack when it is bound to a YouTrack project, local otherwise; the key comes from
-- the slug (upper case without dashes, a leading digit prefixed with P, at most 10 characters; a clash takes a
-- number suffix in creation order). Every project gets the default columns. The manual tasks of a local project
-- (no YouTrack issue) get cards numbered in creation order, assigned to the agent, in the first column of the
-- category their state maps to (CREATED todo; ANALYZING, READY, AWAITING_APPROVAL, RUNNING in_progress; VERIFYING
-- review; BLOCKED, FAILED blocked; COMPLETED, CANCELLED done). The task takes the card's id first; the card is
-- inserted right after it, so foreign keys are checked at commit.
PRAGMA defer_foreign_keys = ON;
-- backfill
WITH src AS (
  SELECT id, created_at, upper(replace(slug, '-', '')) AS s FROM projects
  WHERE id NOT IN (SELECT project_id FROM tracker_settings)
), cand AS (
  SELECT id, created_at, substr(CASE WHEN s GLOB '[0-9]*' THEN 'P' || s ELSE s END, 1, 10) AS k FROM src
), numbered AS (
  SELECT id, k, row_number() OVER (PARTITION BY k ORDER BY created_at, id) AS rn FROM cand
)
INSERT OR IGNORE INTO tracker_settings(project_id, provider, key, updated_at)
SELECT id,
  CASE WHEN id IN (SELECT project_id FROM project_youtrack) THEN 'youtrack' ELSE 'local' END,
  CASE WHEN rn = 1 THEN k ELSE substr(k, 1, 10 - length(rn)) || rn END,
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM numbered ORDER BY rn, id;
-- a suffixed key that clashed with another project's key: fall back to P<rowid>
INSERT OR IGNORE INTO tracker_settings(project_id, provider, key, updated_at)
SELECT id, CASE WHEN id IN (SELECT project_id FROM project_youtrack) THEN 'youtrack' ELSE 'local' END,
  'P' || rowid, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM projects WHERE id NOT IN (SELECT project_id FROM tracker_settings);
-- that one taken too (a slug like "p5"): a random key K<9 hex digits>
INSERT OR IGNORE INTO tracker_settings(project_id, provider, key, updated_at)
SELECT id, CASE WHEN id IN (SELECT project_id FROM project_youtrack) THEN 'youtrack' ELSE 'local' END,
  'K' || substr(hex(randomblob(5)), 1, 9), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM projects WHERE id NOT IN (SELECT project_id FROM tracker_settings);

INSERT INTO tracker_columns(id, project_id, name, position, category, created_at)
SELECT lower(hex(randomblob(16))), s.project_id, d.name, d.position, d.category, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM tracker_settings s CROSS JOIN (
  SELECT 'Backlog' AS name, 0 AS position, 'backlog' AS category
  UNION ALL SELECT 'To do', 1, 'todo'
  UNION ALL SELECT 'In progress', 2, 'in_progress'
  UNION ALL SELECT 'Review', 3, 'review'
  UNION ALL SELECT 'Blocked', 4, 'blocked'
  UNION ALL SELECT 'Done', 5, 'done'
) d
WHERE s.project_id NOT IN (SELECT project_id FROM tracker_columns)
ORDER BY s.project_id, d.position;

UPDATE tasks SET local_issue_id = lower(hex(randomblob(16)))
WHERE local_issue_id IS NULL AND youtrack_issue IS NULL
  AND project_id IN (SELECT project_id FROM tracker_settings WHERE provider = 'local')
  AND project_id IN (SELECT project_id FROM tracker_columns);

INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, priority, assignee, created_by,
  created_at, updated_at)
SELECT n.local_issue_id, n.project_id, n.number,
  COALESCE((SELECT c.id FROM tracker_columns c WHERE c.project_id = n.project_id AND c.category = CASE
     WHEN n.state = 'CREATED' THEN 'todo'
     WHEN n.state IN ('ANALYZING', 'READY', 'AWAITING_APPROVAL', 'RUNNING') THEN 'in_progress'
     WHEN n.state = 'VERIFYING' THEN 'review'
     WHEN n.state IN ('BLOCKED', 'FAILED') THEN 'blocked'
     ELSE 'done' END
   ORDER BY c.position LIMIT 1),
   (SELECT c.id FROM tracker_columns c WHERE c.project_id = n.project_id ORDER BY c.position LIMIT 1)),
  'i' || printf('%09d', n.number) || 'i', n.title, 'normal', 'agent', n.created_by, n.created_at, n.updated_at
FROM (
  SELECT t.local_issue_id, t.project_id, t.state, COALESCE(NULLIF(trim(substr(t.title, 1, 200)), ''), '(untitled)') AS title, t.created_by, t.created_at,
    t.updated_at,
    s.next_seq - 1 + row_number() OVER (PARTITION BY t.project_id ORDER BY t.created_at, t.id) AS number
  FROM tasks t JOIN tracker_settings s ON s.project_id = t.project_id
  WHERE t.local_issue_id IS NOT NULL AND t.local_issue_id NOT IN (SELECT id FROM tracker_issues)
) n;

UPDATE tracker_settings SET next_seq = (SELECT max(number) + 1 FROM tracker_issues i WHERE i.project_id = tracker_settings.project_id)
WHERE next_seq <= (SELECT max(number) FROM tracker_issues i WHERE i.project_id = tracker_settings.project_id);
