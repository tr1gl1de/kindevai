-- KIN-436: a repository without any CI is merged like after a green CI once the merge is allowed, unless the project
-- (or the repository) requires CI. require_ci replaces the switch "merge without CI" and is off by default.
--
-- merge_without_ci = 0 is no decision: every save rewrites all switches, so it is mostly the default. "Require CI" is
-- switched on only where the audit proves that the Owner switched "merge without CI" off: an autonomy.updated entry of
-- that project whose value for that scope had "merge without CI" before the arrow and not after it, while the switch is
-- still off. The values are written by internal/approvals/app (describe/describeOwn): "project" is "<old> → <new>",
-- "repositories", "repositories2", … list "<repo>: <old> → <new>" items joined by "; " (repository names hold neither
-- ": " nor "; ").
--
-- merge_without_ci stays, write-only, for a rollback to an older binary: the platform writes NOT require_ci into it and
-- never reads it again.
ALTER TABLE agent_autonomy ADD COLUMN require_ci INTEGER NOT NULL DEFAULT 0 CHECK (require_ci IN (0, 1));

WITH RECURSIVE
split(project_id, item, rest) AS (
  SELECT e.project_id, '', j.value || '; ' FROM audit_events e, json_each(e.details) j
  WHERE e.kind = 'autonomy.updated' AND j.key GLOB 'repositories*'
  UNION ALL
  SELECT project_id, substr(rest, 1, instr(rest, '; ') - 1), substr(rest, instr(rest, '; ') + 2) FROM split WHERE rest <> ''
),
changes(project_id, repository, change) AS (
  SELECT e.project_id, '', json_extract(e.details, '$.project') FROM audit_events e
  WHERE e.kind = 'autonomy.updated' AND json_extract(e.details, '$.project') IS NOT NULL
  UNION ALL
  SELECT project_id, substr(item, 1, instr(item, ': ') - 1), substr(item, instr(item, ': ') + 2) FROM split
  WHERE instr(item, ': ') > 0
),
switched_off(project_id, repository) AS (
  SELECT project_id, repository FROM changes
  WHERE instr(change, ' → ') > 0
    AND instr(substr(change, 1, instr(change, ' → ') - 1), 'merge without CI') > 0
    AND instr(substr(change, instr(change, ' → ') + 3), 'merge without CI') = 0
)
UPDATE agent_autonomy SET require_ci = 1
WHERE merge_without_ci = 0
  AND EXISTS (SELECT 1 FROM switched_off o WHERE o.project_id = agent_autonomy.project_id AND o.repository = agent_autonomy.repository);

-- One entry for every project whose behaviour changes: a scope that neither merged without CI before nor requires CI now
-- (no stored setting of the project: its default). requireCi names the scopes that keep requiring CI.
INSERT INTO audit_events(occurred_at, actor_type, actor_id, actor_label, kind, project_id, subject, details)
SELECT CAST(strftime('%s', 'now') AS INTEGER) * 1000, 'system', '', 'system', 'autonomy.ci_default_changed', p.id,
  'project:' || p.id,
  json_object('requireCi', COALESCE((SELECT group_concat(CASE a.repository WHEN '' THEN 'project' ELSE a.repository END, ', ')
      FROM agent_autonomy a WHERE a.project_id = p.id AND a.require_ci = 1), 'none'),
    'change', 'a repository without CI checks is merged like after a green CI once the merge is allowed (KIN-436)')
FROM projects p
WHERE NOT EXISTS (SELECT 1 FROM agent_autonomy a WHERE a.project_id = p.id AND a.repository = '')
   OR EXISTS (SELECT 1 FROM agent_autonomy a WHERE a.project_id = p.id AND a.merge_without_ci = 0 AND a.require_ci = 0);
