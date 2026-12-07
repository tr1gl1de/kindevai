-- runners context (KIN-142, KB KIN-A-29 §4): the latest CLI usage-limit snapshot per runner and CLI, as reported on
-- runner.heartbeat (KIN-141). Telemetry only: numbers, times and short labels — never a credential. observed_at is on
-- the Control Plane's clock; an upsert never replaces a newer snapshot with an older one. alerts are the
-- cli_usage_limit_hit (and optional ≥90% notice) alerts raised for its windows and not resolved yet.
CREATE TABLE runner_cli_usage (
  runner_id   TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
  cli         TEXT NOT NULL,
  account     TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL,
  source      TEXT NOT NULL,
  windows     TEXT NOT NULL,             -- JSON [{kind, usedPercent, resetsAt?, windowMinutes?}]
  observed_at TEXT NOT NULL,
  received_at TEXT NOT NULL,
  alerts      TEXT NOT NULL DEFAULT '[]', -- JSON [{level, window, resetsAt}]
  PRIMARY KEY (runner_id, cli)
) STRICT;
