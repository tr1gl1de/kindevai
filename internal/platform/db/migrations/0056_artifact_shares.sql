-- workflow context (KIN-133): external share links of agent artifacts. A row is one link; the link's token is never
-- stored, only its SHA-256 (token_hash). Rows go with their artifact and task (cascade); the artifact sweep removes
-- expired and consumed links. created_by is the user who shared (no foreign key: identity is another context; the
-- link dies when that user can no longer share in the task's project, checked on every use).
CREATE TABLE artifact_shares (
  id               TEXT PRIMARY KEY,
  artifact_id      TEXT NOT NULL REFERENCES agent_artifacts(id) ON DELETE CASCADE,
  task_id          TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  token_hash       BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  created_by       TEXT NOT NULL,
  created_by_login TEXT NOT NULL,
  one_time         INTEGER NOT NULL CHECK (one_time IN (0, 1)),
  created_at       TEXT NOT NULL,
  expires_at       TEXT NOT NULL,
  used_at          TEXT,
  uses             INTEGER NOT NULL DEFAULT 0 CHECK (uses >= 0)
) STRICT;
CREATE INDEX artifact_shares_artifact ON artifact_shares(artifact_id, expires_at);
CREATE INDEX artifact_shares_expires ON artifact_shares(expires_at);
