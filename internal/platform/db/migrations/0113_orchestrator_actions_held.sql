-- orchestrator (KIN-553): the retention pass looks for held actions waiting longer than a day; a partial index keeps that
-- lookup off the whole table.
CREATE INDEX orchestrator_actions_held ON orchestrator_actions(created_at) WHERE status = 'pending_confirmation';
