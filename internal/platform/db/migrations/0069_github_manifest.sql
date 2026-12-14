-- One-click GitHub App (KIN-280): what the App test reads besides the result, and the installation's one manifest flow.
-- slug names the App in github.com/apps/<slug>; installations is a JSON list (NULL: not read yet) of the accounts the App
-- is installed on and the permissions they have not granted.
ALTER TABLE github_app ADD COLUMN slug TEXT NOT NULL DEFAULT '';
ALTER TABLE github_app ADD COLUMN installations TEXT CHECK (installations IS NULL OR json_valid(installations));

-- No credentials here: the state given to GitHub and the Owner's session only as SHA-256, the temporary code encrypted in
-- integration_secrets ("github.manifest_code") until it is exchanged.
CREATE TABLE github_manifest (
  id              INTEGER PRIMARY KEY CHECK (id = 1),
  flow_id         TEXT NOT NULL,
  user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_hash    BLOB NOT NULL,
  state_hash      BLOB,
  status          TEXT NOT NULL CHECK (status IN ('open', 'exchanging', 'done', 'failed')),
  code            TEXT NOT NULL DEFAULT '',
  organization    TEXT NOT NULL DEFAULT '',
  administration  INTEGER NOT NULL CHECK (administration IN (0, 1)),
  webhook         INTEGER NOT NULL CHECK (webhook IN (0, 1)),
  return_origin   TEXT NOT NULL,
  replaces_app_id INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL,
  expires_at      TEXT NOT NULL
) STRICT;
