-- KIN-510: the repository's own settings are the source of truth; the control plane no longer keeps what runners
-- reported of the agent settings (agent_settings_seen) nor the Owner's approvals of widening lines
-- (agent_settings_approvals). Both tables of 0098 are dropped.
DROP INDEX IF EXISTS agent_settings_seen_by_time;
DROP TABLE IF EXISTS agent_settings_seen;
DROP TABLE IF EXISTS agent_settings_approvals;
