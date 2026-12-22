-- integrations context (KIN-613): a new GitHub App or private key is tested beside the one in use and replaces it only
-- once GitHub accepts it. At most one waits; its credentials are the secrets "github.app_private_key_candidate" and
-- "github.webhook_secret_candidate" (integration_secrets), deleted with the result. accepted_at: GitHub accepted it, but
-- repositories would lose access, so it waits for the Owner. The row of a refused one stays, so that the Owner sees why.
CREATE TABLE github_candidate (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  app_id             INTEGER NOT NULL,
  slug               TEXT NOT NULL DEFAULT '',
  updated_at         TEXT NOT NULL,
  check_status       TEXT NOT NULL CHECK (check_status IN ('pending', 'ok', 'failed')),
  check_id           TEXT NOT NULL,
  check_code         TEXT NOT NULL DEFAULT '',
  check_detail       TEXT NOT NULL DEFAULT '',
  check_requested_at TEXT,
  checked_at         TEXT,
  accepted_at        TEXT,
  clear_webhook      INTEGER NOT NULL DEFAULT 0,
  installations      TEXT, -- JSON, as in github_app
  access             TEXT  -- JSON: what the test found out about each repository
) STRICT;
