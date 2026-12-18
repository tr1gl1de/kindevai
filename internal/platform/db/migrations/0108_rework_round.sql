-- workflow context (KIN-516): the Owner's rework rounds of a step's published branch and the Owner's comment of the
-- current round. Additive: existing rows had none.
ALTER TABLE workflow_steps ADD COLUMN rework_round    INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN rework_feedback TEXT    NOT NULL DEFAULT '';
