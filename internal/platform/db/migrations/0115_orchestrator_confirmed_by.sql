-- orchestrator (KIN-592): who confirmed a held action, on whose rights it runs. '' for one that was never held and for one
-- confirmed before this column existed (its reason is still needs_confirmation): that one is never run again by itself.
ALTER TABLE orchestrator_actions ADD COLUMN confirmed_by TEXT NOT NULL DEFAULT '';
