-- KIN-216 (KB KIN-A-30 §12/§13, RFC KIN-A-31 §3.9/§3.10): runner schedules and the policy after a host boot.
-- Additive: new nullable/defaulted columns only; existing rows keep today's behaviour (always on, respect_policy).
--
-- ghrunner_nodes.schedule: the node's schedule (protocol.Schedule JSON: IANA timezone + weekly windows); NULL =
-- always on. on_boot: resume | stay_off | respect_policy; '' = respect_policy.
ALTER TABLE ghrunner_nodes ADD COLUMN schedule TEXT;
ALTER TABLE ghrunner_nodes ADD COLUMN on_boot TEXT NOT NULL DEFAULT '';
-- ghrunners.schedule: a runner's override of its node's schedule; NULL = the node's.
ALTER TABLE ghrunners ADD COLUMN schedule TEXT;
