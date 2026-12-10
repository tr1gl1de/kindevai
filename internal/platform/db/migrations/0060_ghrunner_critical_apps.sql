-- KIN-217 (KB KIN-A-30 §8, RFC KIN-A-31 §3.4): the Owner's flag that a node hosts critical third-party applications.
-- host-socket runners (the job is root on the node, its containers unlimited) need an explicit confirmation there.
-- Additive: new nullable/defaulted columns only.
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps_by TEXT;
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps_at TEXT;
