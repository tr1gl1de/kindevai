-- provisioning context (KIN-210, KB KIN-A-30 §4): SSH host keys the Owner confirmed and provisioning jobs.
-- SSH credentials and enrollment tokens are never stored (owner decision, KIN-A-31 §9): no column can hold them.
-- A confirmed key is replaced only by forgetting it first; a job's preflight, plan and log are JSON written by the
-- Control Plane from the server's (untrusted, bounded, scrubbed) output.
CREATE TABLE ssh_known_hosts (
  host         TEXT NOT NULL,
  port         INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
  key_type     TEXT NOT NULL,
  fingerprint  TEXT NOT NULL,
  confirmed_by TEXT NOT NULL,
  confirmed_at TEXT NOT NULL,
  PRIMARY KEY (host, port)
) STRICT;

CREATE TABLE provisioning_jobs (
  id          TEXT PRIMARY KEY,
  host        TEXT NOT NULL,
  port        INTEGER NOT NULL,
  login_user  TEXT NOT NULL,
  auth_method TEXT NOT NULL CHECK (auth_method IN ('password', 'key')),
  privilege   TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL CHECK (status IN ('checking', 'awaiting_confirmation', 'installing', 'succeeded', 'failed', 'cancelled')),
  preflight   TEXT,
  plan        TEXT,
  error_code  TEXT NOT NULL DEFAULT '',
  error       TEXT NOT NULL DEFAULT '',
  token_id    TEXT NOT NULL DEFAULT '',
  log         TEXT NOT NULL DEFAULT '[]',
  created_by  TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL,
  finished_at TEXT
) STRICT;
CREATE INDEX provisioning_jobs_created ON provisioning_jobs(created_at);
CREATE INDEX provisioning_jobs_unfinished ON provisioning_jobs(status) WHERE status NOT IN ('succeeded', 'failed', 'cancelled');
