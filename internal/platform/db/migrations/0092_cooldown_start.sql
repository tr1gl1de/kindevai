-- routing context (KIN-408): a CLI hold remembers when it began, so the Agents page shows the time left against the
-- whole hold. Empty for holds stored before: the page then shows the time left without a share.
ALTER TABLE agent_cooldowns ADD COLUMN started_at TEXT NOT NULL DEFAULT '';
