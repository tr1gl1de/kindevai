-- integrations context (KIN-321): the YouTrack projects the connection's token can see, read in the background so that the
-- Owner links a project by choosing it. Replaced as a whole by every successful reading; emptied with the connection.
CREATE TABLE youtrack_projects (
  id         TEXT PRIMARY KEY,
  short_name TEXT NOT NULL UNIQUE,
  name       TEXT NOT NULL,
  archived   INTEGER NOT NULL DEFAULT 0 CHECK (archived IN (0, 1))
) STRICT;

-- The last reading (check_*) and the age of the stored projects (read_at: the last successful one).
CREATE TABLE youtrack_project_list (
  id                 INTEGER PRIMARY KEY CHECK (id = 1),
  check_status       TEXT NOT NULL CHECK (check_status IN ('none', 'pending', 'ok', 'failed')),
  check_id           TEXT NOT NULL DEFAULT '',
  check_code         TEXT NOT NULL DEFAULT '',
  check_detail       TEXT NOT NULL DEFAULT '',
  check_requested_at TEXT,
  checked_at         TEXT,
  read_at            TEXT,
  truncated          INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0, 1))
) STRICT;
