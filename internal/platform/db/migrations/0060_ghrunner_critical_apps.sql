-- KIN-217 (KB KIN-A-30 §8, RFC KIN-A-31 §3.4): the Owner's flag that a node hosts critical third-party applications.
-- host-socket runners (the job is root on the node, its containers unlimited) need an explicit confirmation there.
-- Additive: new nullable/defaulted columns only.
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps_by TEXT;
ALTER TABLE ghrunner_nodes ADD COLUMN critical_apps_at TEXT;
-- The agent's latest count of containers on the node's Docker daemon that Kindevai does not own (with every
-- runner.workloads.status); NULL: unknown. A count older than a few minutes counts as unknown (protected).
ALTER TABLE ghrunner_nodes ADD COLUMN foreign_containers INTEGER;
ALTER TABLE ghrunner_nodes ADD COLUMN foreign_at TEXT;
