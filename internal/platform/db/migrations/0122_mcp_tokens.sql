-- identity context (KIN-644): tokens a user's own coding agent presents to /mcp. Only the SHA-256 of the value is
-- kept. A revoked token is deleted (the audit log keeps who did it). all_projects 0: mcp_token_projects lists them.
CREATE TABLE mcp_tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  mode         TEXT NOT NULL CHECK (mode IN ('read', 'act')),
  all_projects INTEGER NOT NULL,
  hash         BLOB NOT NULL UNIQUE,
  hint         TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  last_used_at TEXT,
  expires_at   TEXT
) STRICT;

CREATE INDEX mcp_tokens_user ON mcp_tokens(user_id);

CREATE TABLE mcp_token_projects (
  token_id   TEXT NOT NULL REFERENCES mcp_tokens(id) ON DELETE CASCADE,
  project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  PRIMARY KEY (token_id, project_id)
) STRICT;
