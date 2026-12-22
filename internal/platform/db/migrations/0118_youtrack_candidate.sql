-- integrations context (KIN-589): a new address or token of a YouTrack connection that may work is tested first and
-- replaces it only once YouTrack accepts it. At most one waits; its token is the secret "youtrack.token_candidate"
-- (integration_secrets), deleted with the result. The row of a refused one stays, so that the Owner sees why.
CREATE TABLE youtrack_candidate (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  base_url           TEXT NOT NULL,
  updated_at         TEXT NOT NULL,
  check_status       TEXT NOT NULL CHECK (check_status IN ('pending', 'failed')),
  check_id           TEXT NOT NULL,
  check_code         TEXT NOT NULL DEFAULT '',
  check_detail       TEXT NOT NULL DEFAULT '',
  check_requested_at TEXT,
  checked_at         TEXT
) STRICT;
