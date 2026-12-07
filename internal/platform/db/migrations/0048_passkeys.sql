-- identity context (KIN-147): passkeys (WebAuthn discoverable credentials) and their single-use challenges.

-- WebAuthn user handle: 64 random bytes per user, never the user id or the login.
CREATE TABLE webauthn_user_handles (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  handle  BLOB NOT NULL UNIQUE CHECK (length(handle) = 64)
) STRICT;

-- Registered credentials. public_key is the COSE public key; nothing secret is stored. Disabling a user or
-- resetting the password keeps them (sign-in checks the account state); deleting the user removes them.
CREATE TABLE webauthn_credentials (
  id               TEXT PRIMARY KEY,
  user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id    BLOB NOT NULL UNIQUE CHECK (length(credential_id) BETWEEN 1 AND 1023),
  public_key       BLOB NOT NULL,
  attestation_type TEXT NOT NULL DEFAULT '',
  sign_count       INTEGER NOT NULL DEFAULT 0 CHECK (sign_count >= 0),
  aaguid           BLOB NOT NULL DEFAULT x'',
  transports       TEXT NOT NULL DEFAULT '',
  attachment       TEXT NOT NULL DEFAULT '',
  user_verified    INTEGER NOT NULL DEFAULT 0,
  backup_eligible  INTEGER NOT NULL DEFAULT 0,
  backup_state     INTEGER NOT NULL DEFAULT 0,
  name             TEXT NOT NULL,
  created_at       TEXT NOT NULL,
  last_used_at     TEXT
) STRICT;
CREATE INDEX webauthn_credentials_user ON webauthn_credentials(user_id, created_at);

-- Single-use challenges; the client holds only an opaque id (its SHA-256 is the key). user_id and session_hash
-- are NULL for sign-in challenges (KIN-150); scope is for step-up (KIN-152). Consumed with a conditional UPDATE.
CREATE TABLE webauthn_challenges (
  id_hash      BLOB PRIMARY KEY CHECK (length(id_hash) = 32),
  user_id      TEXT REFERENCES users(id) ON DELETE CASCADE,
  session_hash BLOB,
  purpose      TEXT NOT NULL CHECK (purpose IN ('register', 'login', 'step_up')),
  scope        TEXT NOT NULL DEFAULT '',
  challenge    BLOB NOT NULL CHECK (length(challenge) = 32),
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  used_at      TEXT
) STRICT;
CREATE INDEX webauthn_challenges_expires ON webauthn_challenges(expires_at);
