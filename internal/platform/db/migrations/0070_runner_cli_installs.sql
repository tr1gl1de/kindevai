-- runners context (KIN-290): the AI CLI installs the Owner asked runners for, so that only one runs per runner, the
-- outcome is audited once and a reported outcome no one asked for is ignored. Times are Unix ms. A runner's requests
-- older than 90 days are dropped when it gets a new one.
CREATE TABLE runner_cli_installs (
  request_id   TEXT PRIMARY KEY CHECK (request_id <> ''),
  runner_id    TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
  cli          TEXT NOT NULL CHECK (cli <> ''),
  requested_at INTEGER NOT NULL,
  status       TEXT NOT NULL DEFAULT '' CHECK (status IN ('', 'installed', 'failed')),
  version      TEXT NOT NULL DEFAULT '',
  code         TEXT NOT NULL DEFAULT '',
  finished_at  INTEGER
) STRICT;
CREATE INDEX runner_cli_installs_runner ON runner_cli_installs(runner_id, requested_at);
