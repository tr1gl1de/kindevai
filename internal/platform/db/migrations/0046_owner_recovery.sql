-- identity context (KIN-149): one-time Owner recovery links issued from the host shell (`ai-platform recover-owner`).
-- Only the SHA-256 of the 256-bit token is stored; a new link revokes the user's pending ones.
CREATE TABLE owner_recovery_tokens (
  id          TEXT PRIMARY KEY,
  token_hash  BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at  TEXT NOT NULL,
  expires_at  TEXT NOT NULL,
  consumed_at TEXT,
  revoked_at  TEXT,
  CHECK (consumed_at IS NULL OR revoked_at IS NULL)
) STRICT;
CREATE INDEX owner_recovery_tokens_user ON owner_recovery_tokens(user_id);
