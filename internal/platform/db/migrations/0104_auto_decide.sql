-- Agent autonomy (KIN-482): when the agent asks for a decision, take its recommended option instead of waiting for the
-- owner (L0/L1 choices only, never a confirmation). Off for every existing setting.
ALTER TABLE agent_autonomy ADD COLUMN auto_decide INTEGER NOT NULL DEFAULT 0 CHECK (auto_decide IN (0, 1));

-- A request answered with the agent's recommendation by that setting (nobody answered it); 0 for every earlier one.
ALTER TABLE decision_requests ADD COLUMN auto INTEGER NOT NULL DEFAULT 0 CHECK (auto IN (0, 1));
