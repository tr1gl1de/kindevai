-- workflow context (KIN-229): retention of plan chat attachments. A purged attachment's file is gone (its task
-- finished, it passed the maximum age, or a manager deleted it); its row stays so the chat shows what was there.
-- Additive: nullable columns only; existing rows stay live.
ALTER TABLE plan_discussion_attachments ADD COLUMN purged_at TEXT;
ALTER TABLE plan_discussion_attachments ADD COLUMN purge_reason TEXT
  CHECK (purge_reason IN ('task_finished', 'expired', 'deleted'));
CREATE INDEX plan_discussion_attachments_live ON plan_discussion_attachments(task_id, created_at)
  WHERE purged_at IS NULL AND message_id IS NOT NULL;
