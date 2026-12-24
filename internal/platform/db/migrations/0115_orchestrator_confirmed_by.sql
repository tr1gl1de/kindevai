-- orchestrator (KIN-592): who confirmed a held action, on whose rights it runs, and when. '' for one that was never held and
-- for one confirmed before these columns existed (its reason is still needs_confirmation): that one is never run again by
-- itself. The partial index keeps the periodic look for actions left accepted off the whole table.
ALTER TABLE orchestrator_actions ADD COLUMN confirmed_by TEXT NOT NULL DEFAULT '';
ALTER TABLE orchestrator_actions ADD COLUMN confirmed_at TEXT NOT NULL DEFAULT '';
CREATE INDEX orchestrator_actions_accepted ON orchestrator_actions(seq) WHERE status = 'accepted';
