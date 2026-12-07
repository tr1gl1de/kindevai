-- migrate: foreign-keys-off
-- identity context (KIN-148): Telegram Login on the website. user_sessions is rebuilt because SQLite cannot change
-- the CHECK on via: it now also allows telegram_web, and passkey for the passkey sign-in (KIN-150).
CREATE TABLE user_sessions_new (
  token_hash   BLOB PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  via          TEXT NOT NULL DEFAULT 'password' CHECK (via IN ('password', 'telegram', 'telegram_web', 'passkey'))
) STRICT;
INSERT INTO user_sessions_new(token_hash, user_id, created_at, last_seen_at, expires_at, via)
  SELECT token_hash, user_id, created_at, last_seen_at, expires_at, via FROM user_sessions;
DROP TABLE user_sessions;
ALTER TABLE user_sessions_new RENAME TO user_sessions;
CREATE INDEX user_sessions_expires ON user_sessions(expires_at);
CREATE INDEX user_sessions_user ON user_sessions(user_id);

-- Single use of a signed Telegram Login result: the SHA-256 of its signature is kept until the result could no
-- longer be accepted anyway (auth_date + 10 min), then purged.
CREATE TABLE telegram_web_logins (
  digest     BLOB PRIMARY KEY,
  expires_at TEXT NOT NULL
) STRICT, WITHOUT ROWID;
CREATE INDEX telegram_web_logins_expires ON telegram_web_logins(expires_at);
