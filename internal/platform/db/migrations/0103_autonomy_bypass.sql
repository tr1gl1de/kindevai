-- Agent autonomy (KIN-479): an implementer's AI CLI runs with its permission prompts off. The runner grants it only
-- inside the verified strict-egress sandbox and refuses the attempt elsewhere. Off for every existing setting.
ALTER TABLE agent_autonomy ADD COLUMN bypass_permissions INTEGER NOT NULL DEFAULT 0 CHECK (bypass_permissions IN (0, 1));

-- The step's current claim was sent with the bypass: switching it off takes the attempt back (cancel, run again).
ALTER TABLE workflow_steps ADD COLUMN bypass INTEGER NOT NULL DEFAULT 0 CHECK (bypass IN (0, 1));
