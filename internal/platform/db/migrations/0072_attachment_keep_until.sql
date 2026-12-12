-- workflow context (KIN-297): files of the plan chat that were stored before the retention rules existed (0062,
-- KIN-229) were kept with their task. The rules must not remove them right after an upgrade: such a file stays 30 days
-- from the start that brought the rules (when 0062 was applied), whatever the configured periods; then the rules apply.
-- NULL: no hold. Files uploaded since 0062 get none. Card files (0063) are newer than the rules.
ALTER TABLE plan_discussion_attachments ADD COLUMN keep_until TEXT;
UPDATE plan_discussion_attachments
SET keep_until = (SELECT strftime('%Y-%m-%dT%H:%M:%S', applied_at, '+30 days') || '.000000000Z'
  FROM schema_migrations WHERE version = 62)
WHERE purged_at IS NULL AND message_id IS NOT NULL
  AND substr(created_at, 1, 19) < (SELECT substr(applied_at, 1, 19) FROM schema_migrations WHERE version = 62);
CREATE INDEX plan_discussion_attachments_kept ON plan_discussion_attachments(keep_until)
  WHERE keep_until IS NOT NULL AND purged_at IS NULL;
