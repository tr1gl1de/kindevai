-- identity context (KIN-137): step-up confirmation for dangerous Owner actions. Both tables reference the session
-- that asked (user_sessions.token_hash) with ON DELETE CASCADE, so logout, session revocation and session expiry
-- remove its grants and challenges. Grants are single use (used_at) and short-lived (5 min); challenges wait at
-- most 2 minutes for the user's Telegram answer.
CREATE TABLE step_up_grants (
  id           TEXT PRIMARY KEY,
  session_hash BLOB NOT NULL REFERENCES user_sessions(token_hash) ON DELETE CASCADE,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  scope        TEXT NOT NULL,
  method       TEXT NOT NULL, -- open set (password, telegram, later passkey): validated by the domain
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  used_at      TEXT
) STRICT;
CREATE INDEX step_up_grants_session ON step_up_grants(session_hash, scope);
CREATE INDEX step_up_grants_expires ON step_up_grants(expires_at);

CREATE TABLE step_up_challenges (
  id           TEXT PRIMARY KEY,
  session_hash BLOB NOT NULL REFERENCES user_sessions(token_hash) ON DELETE CASCADE,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  scope        TEXT NOT NULL,
  telegram_id  INTEGER NOT NULL CHECK (telegram_id > 0),
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  decision     TEXT NOT NULL DEFAULT 'pending' CHECK (decision IN ('pending', 'granted', 'denied')),
  decided_at   TEXT
) STRICT;
CREATE INDEX step_up_challenges_expires ON step_up_challenges(expires_at);
