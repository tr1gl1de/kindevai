-- tracker context (KIN-250): retention of card attachments, as for the plan chat (0062, KIN-229). A purged file is
-- gone (its card's task finished, the card is done, it passed the maximum age, or someone deleted it); its row stays
-- so the card shows what was there and its digest still guards the task's commits. Additive: nullable columns only.
ALTER TABLE tracker_attachments ADD COLUMN purged_at TEXT;
ALTER TABLE tracker_attachments ADD COLUMN purge_reason TEXT
  CHECK (purge_reason IN ('task_finished', 'card_done', 'expired', 'deleted'));
CREATE INDEX tracker_attachments_live ON tracker_attachments(created_at) WHERE purged_at IS NULL;
