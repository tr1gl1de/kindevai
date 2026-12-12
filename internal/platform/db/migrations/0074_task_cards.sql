-- tracker context (KIN-296): until this release a task created on the Tasks page of a project on the built-in board
-- got no card. Each such task gets its card here, like the manual tasks that existed before the board (0064): the same
-- columns, assigned to the agent, at the end of the column, numbered after the project's cards.
-- Left alone are tasks that lost their card on purpose: everything up to 0064 got a card then, so a task without one
-- is an earlier run of its card, or the card was deleted; the same goes for later tasks that a card started (its
-- history, the agent's comments and the audit log, which outlives the card, name them).
-- A project whose board was never opened has no settings yet (they are created on first use): the first statements are
-- those of 0064. Only missing rows are added, so running it again changes nothing.
PRAGMA defer_foreign_keys = ON;
-- backfill
CREATE TEMP TABLE task_cards_todo AS
SELECT t.id AS task_id FROM tasks t
WHERE t.local_issue_id IS NULL AND t.youtrack_issue IS NULL
  AND substr(t.created_at, 1, 19) >= (SELECT substr(applied_at, 1, 19) FROM schema_migrations WHERE version = 64)
  AND NOT EXISTS (SELECT 1 FROM project_youtrack y WHERE y.project_id = t.project_id
    AND NOT EXISTS (SELECT 1 FROM tracker_settings s WHERE s.project_id = t.project_id))
  AND NOT EXISTS (SELECT 1 FROM tracker_settings s WHERE s.project_id = t.project_id AND s.provider != 'local')
  AND t.id NOT IN (SELECT new FROM tracker_issue_events WHERE field = 'run')
  AND t.id NOT IN (SELECT task_id FROM tracker_comments WHERE task_id IS NOT NULL)
  AND t.id NOT IN (SELECT json_extract(details, '$.task') FROM audit_events
    WHERE kind = 'tracker.run_started' AND json_extract(details, '$.task') IS NOT NULL);

WITH src AS (
  SELECT id, created_at, upper(replace(slug, '-', '')) AS s FROM projects
  WHERE id IN (SELECT t.project_id FROM tasks t JOIN task_cards_todo c ON c.task_id = t.id)
    AND id NOT IN (SELECT project_id FROM tracker_settings)
), cand AS (
  SELECT id, created_at, substr(CASE WHEN s GLOB '[0-9]*' THEN 'P' || s ELSE s END, 1, 10) AS k FROM src
), numbered AS (
  SELECT id, k, row_number() OVER (PARTITION BY k ORDER BY created_at, id) AS rn FROM cand
)
INSERT OR IGNORE INTO tracker_settings(project_id, provider, key, updated_at)
SELECT id, 'local', CASE WHEN rn = 1 THEN k ELSE substr(k, 1, 10 - length(rn)) || rn END,
  strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM numbered ORDER BY rn, id;
-- the key is another project's (or too short): a random one, as in 0064
INSERT INTO tracker_settings(project_id, provider, key, updated_at)
SELECT DISTINCT t.project_id, 'local', 'K' || substr(hex(randomblob(5)), 1, 9), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
FROM tasks t JOIN task_cards_todo c ON c.task_id = t.id
WHERE t.project_id NOT IN (SELECT project_id FROM tracker_settings)
GROUP BY t.project_id;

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
WHERE s.project_id IN (SELECT t.project_id FROM tasks t JOIN task_cards_todo c ON c.task_id = t.id)
  AND s.project_id NOT IN (SELECT project_id FROM tracker_columns)
ORDER BY s.project_id, d.position;

UPDATE tasks SET local_issue_id = lower(hex(randomblob(16))) WHERE id IN (SELECT task_id FROM task_cards_todo);

INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, priority, assignee, created_by,
  created_at, updated_at)
SELECT p.local_issue_id, p.project_id, p.number, p.column_id,
  -- behind the column's last card: a longer rank with the same beginning sorts after it
  CASE WHEN length(p.last) <= 40 THEN p.last ELSE '' END || 'i' || printf('%09d', p.number) || 'i',
  p.title, 'normal', 'agent', p.created_by, p.created_at, p.updated_at
FROM (
  SELECT n.*, COALESCE((SELECT max(i.rank) FROM tracker_issues i WHERE i.column_id = n.column_id), '') AS last
  FROM (
    SELECT t.local_issue_id, t.project_id, t.created_by, t.created_at, t.updated_at,
      COALESCE(NULLIF(trim(substr(t.title, 1, 200)), ''), '(untitled)') AS title,
      s.next_seq - 1 + row_number() OVER (PARTITION BY t.project_id ORDER BY t.created_at, t.id) AS number,
      COALESCE((SELECT c.id FROM tracker_columns c WHERE c.project_id = t.project_id AND c.category = CASE
         WHEN t.state = 'CREATED' THEN 'todo'
         WHEN t.state IN ('ANALYZING', 'READY', 'AWAITING_APPROVAL', 'RUNNING') THEN 'in_progress'
         WHEN t.state = 'VERIFYING' THEN 'review'
         WHEN t.state IN ('BLOCKED', 'FAILED') THEN 'blocked'
         ELSE 'done' END
       ORDER BY c.position LIMIT 1),
       (SELECT c.id FROM tracker_columns c WHERE c.project_id = t.project_id ORDER BY c.position LIMIT 1)) AS column_id
    FROM tasks t JOIN task_cards_todo c ON c.task_id = t.id JOIN tracker_settings s ON s.project_id = t.project_id
  ) n
) p;

UPDATE tracker_settings SET board_version = board_version + 1,
  next_seq = (SELECT max(number) + 1 FROM tracker_issues i WHERE i.project_id = tracker_settings.project_id)
WHERE next_seq <= (SELECT max(number) FROM tracker_issues i WHERE i.project_id = tracker_settings.project_id);

DROP TABLE task_cards_todo;
