-- runners context (KIN-209, KB KIN-A-31 §3.6): each runner's latest node metrics (runner.metrics), overwritten on
-- every accepted sample. sample is the protocol.Metrics JSON without hardware; hardware is the last inventory the
-- runner reported (it is sent only when it changed). Times are the Control Plane's clock.
CREATE TABLE node_metrics_latest (
  runner_id   TEXT PRIMARY KEY REFERENCES runners(id) ON DELETE CASCADE,
  sample      TEXT NOT NULL,
  hardware    TEXT,
  sampled_at  TEXT NOT NULL,
  received_at TEXT NOT NULL
) STRICT;
