-- identity context (KIN-176): the active sessions list on the Security page. Each session gets a public random id
-- (the token hash never leaves the server), the User-Agent it signed in with and a coarse network hint (IPv4 /24,
-- IPv6 /48 — never the full address). Sessions opened before this migration get an id and no client details.
ALTER TABLE user_sessions ADD COLUMN id TEXT NOT NULL DEFAULT '';
ALTER TABLE user_sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';
ALTER TABLE user_sessions ADD COLUMN address_hint TEXT NOT NULL DEFAULT '';
UPDATE user_sessions SET id = lower(hex(randomblob(16))) WHERE id = '';
CREATE UNIQUE INDEX user_sessions_id ON user_sessions(id) WHERE id <> '';
