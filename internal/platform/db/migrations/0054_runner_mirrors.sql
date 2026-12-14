-- runners context (KIN-168): the per-mirror breakdown of a machine's last space-consumer measurement (KB KIN-A-26),
-- replaced with it; names only ("owner/name"), never a runner path.
CREATE TABLE storage_mirrors (
  machine_id  TEXT NOT NULL,
  repository  TEXT NOT NULL,
  bytes       INTEGER NOT NULL CHECK (bytes >= 0),
  partial     INTEGER NOT NULL CHECK (partial IN (0, 1)),
  measured_at TEXT NOT NULL,
  PRIMARY KEY (machine_id, repository)
) STRICT;

-- The Owner's "prune unused mirrors" requests and the runner's results (mirrors.prune, KB KIN-A-16).
CREATE TABLE mirror_prunes (
  id           TEXT PRIMARY KEY,
  runner_id    TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
  requested_by TEXT NOT NULL,
  requested_at TEXT NOT NULL,
  status       TEXT NOT NULL CHECK (status IN ('pending', 'done', 'failed')),
  code         TEXT NOT NULL DEFAULT '',
  removed      TEXT NOT NULL DEFAULT '[]', -- JSON [{repository, bytes}]
  skipped      INTEGER NOT NULL DEFAULT 0 CHECK (skipped >= 0),
  freed_bytes  INTEGER NOT NULL DEFAULT 0 CHECK (freed_bytes >= 0),
  completed_at TEXT,
  CHECK ((status = 'pending') = (completed_at IS NULL))
) STRICT;
CREATE INDEX mirror_prunes_runner ON mirror_prunes(runner_id, requested_at);
