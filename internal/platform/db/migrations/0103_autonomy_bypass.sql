-- Agent autonomy (KIN-479): an implementer's AI CLI runs with its permission prompts off. The runner grants it only
-- inside the verified strict-egress sandbox and refuses the attempt elsewhere. Off for every existing setting.
ALTER TABLE agent_autonomy ADD COLUMN bypass_permissions INTEGER NOT NULL DEFAULT 0 CHECK (bypass_permissions IN (0, 1));
