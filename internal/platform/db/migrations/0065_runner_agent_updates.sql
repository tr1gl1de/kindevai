-- runners context (KIN-259): the agent updates the Control Plane asked runners for. A reported outcome is checked
-- against its request (the runner's own user can forge what it reports); the first consistent outcome finishes it.
-- Times are Unix ms. A runner's requests older than 90 days are dropped when it gets a new one.
CREATE TABLE runner_agent_updates (
  request_id   TEXT PRIMARY KEY CHECK (request_id <> ''),
  runner_id    TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
  from_version TEXT NOT NULL,
  to_version   TEXT NOT NULL CHECK (to_version <> ''),
  requested_at INTEGER NOT NULL,
  status       TEXT NOT NULL DEFAULT '' CHECK (status IN ('', 'updated', 'rolled_back', 'failed')),
  finished_at  INTEGER
) STRICT;
CREATE INDEX runner_agent_updates_runner ON runner_agent_updates(runner_id, requested_at);
