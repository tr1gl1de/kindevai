-- The Owner's decision per runner about the egress address check (KIN-289): AI CLIs start only from the expected public
-- IPv4 ('check'), or the check is skipped ('skip'). No row: not decided, the runner gets no AI work. The address itself
-- is the runner's effective expected_ipv4; what a runner measured is never stored.
CREATE TABLE network_runner_checks (
  runner_id  TEXT PRIMARY KEY, -- an id of the runners context (no FK across contexts)
  mode       TEXT NOT NULL CHECK (mode IN ('undecided', 'check', 'skip', 'legacy')),
  decided_by TEXT NOT NULL DEFAULT '',
  decided_at TEXT NOT NULL
) STRICT;

-- Runners that already work keep working as if skipped; the UI asks the Owner to choose. Pending ones count as new.
INSERT INTO network_runner_checks (runner_id, mode, decided_at)
  SELECT id, 'legacy', strftime('%Y-%m-%dT%H:%M:%SZ', 'now') FROM runners WHERE status IN ('approved', 'disabled');

-- The configuration command is identified by its revision: without a new one, runners would never receive the decision.
UPDATE network_state SET revision = revision + 1 WHERE id = 1;
