-- How the bot reaches the Telegram Bot API: when it polls for updates and through which proxy. The Owner changes it in
-- the panel; the running poller and sender reload it by generation, which grows with every saved change. The proxy
-- login and password are not here: they are in the encrypted vault (slot telegram.proxy_credentials).
CREATE TABLE telegram_connection (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  update_mode  TEXT NOT NULL CHECK (update_mode IN ('on_demand', 'always')),
  proxy_scheme TEXT NOT NULL DEFAULT '' CHECK (proxy_scheme IN ('', 'http', 'https', 'socks5')), -- '': no proxy
  proxy_host   TEXT NOT NULL DEFAULT '',
  proxy_port   INTEGER NOT NULL DEFAULT 0 CHECK (proxy_port BETWEEN 0 AND 65535),
  generation   INTEGER NOT NULL CHECK (generation > 0),
  updated_at   TEXT NOT NULL,
  CHECK ((proxy_scheme = '') = (proxy_host = '') AND (proxy_scheme = '') = (proxy_port = 0))
) STRICT;

-- The latest "check connection" run (getMe through the current settings, made by the outbox worker). A failure is
-- stored as a reason code, never as the error text: that could quote the proxy address with its credentials.
CREATE TABLE telegram_connection_checks (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  check_id     TEXT NOT NULL CHECK (check_id <> ''),
  state        TEXT NOT NULL CHECK (state IN ('pending', 'ok', 'failed')),
  reason       TEXT NOT NULL DEFAULT '',
  bot_username TEXT NOT NULL DEFAULT '',
  generation   INTEGER NOT NULL CHECK (generation >= 0), -- the settings the check was requested for; 0: the defaults
  requested_at TEXT NOT NULL,
  finished_at  TEXT,
  CHECK ((state = 'pending') = (finished_at IS NULL)),
  CHECK ((state = 'failed') = (reason <> ''))
) STRICT;
