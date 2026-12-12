-- tracker context (KIN-252; RFC KB KIN-A-34 §9, §12-3): the import of open YouTrack issues into the local board.
-- Additive: new tables only.

-- Where an imported card came from. One row per source issue and project makes the import idempotent; the issue is
-- identified by YouTrack's internal id (the readable id changes when an issue moves). The row outlives its card
-- (issue_id NULL), so a card deleted from the board is not created again by the next import.
CREATE TABLE tracker_issue_sources (
  project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  instance     TEXT NOT NULL,               -- base URL of the YouTrack instance
  external_id  TEXT NOT NULL CHECK (external_id <> ''),
  external_key TEXT NOT NULL,
  issue_id     TEXT REFERENCES tracker_issues(id) ON DELETE SET NULL,
  imported_at  TEXT NOT NULL,
  links        TEXT NOT NULL DEFAULT '[]', -- JSON: [{kind, to}], the issue's links until they are added to the card
  linked       INTEGER NOT NULL DEFAULT 0 CHECK (linked IN (0, 1)),
  PRIMARY KEY (project_id, instance, external_id)
) STRICT;
CREATE UNIQUE INDEX tracker_issue_sources_issue ON tracker_issue_sources(issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX tracker_issue_sources_unlinked ON tracker_issue_sources(project_id, instance) WHERE linked = 0;

-- The project's latest import: its preview, progress and result. step numbers its outbox messages.
CREATE TABLE tracker_imports (
  id             TEXT PRIMARY KEY,
  project_id     TEXT NOT NULL UNIQUE REFERENCES projects(id) ON DELETE CASCADE,
  source_project TEXT NOT NULL,
  instance       TEXT NOT NULL,
  requested_by   TEXT NOT NULL DEFAULT '',
  state          TEXT NOT NULL CHECK (state IN ('previewing', 'ready', 'importing', 'linking', 'completed', 'failed',
                   'cancelled')),
  resume_state   TEXT NOT NULL DEFAULT '' CHECK (resume_state IN ('', 'importing', 'linking')),
  step           INTEGER NOT NULL DEFAULT 1 CHECK (step >= 1),
  scanned        INTEGER NOT NULL DEFAULT 0, -- where the next preview page starts
  truncated      INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0, 1)),
  state_columns  TEXT NOT NULL DEFAULT '{}', -- JSON: YouTrack state name -> column id
  totals         TEXT NOT NULL DEFAULT '{}', -- JSON: what was imported besides cards and what was left out
  error_code     TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL,
  updated_at     TEXT NOT NULL,
  finished_at    TEXT
) STRICT;

-- The issues the preview found, in source order; the import works them off one by one.
CREATE TABLE tracker_import_items (
  import_id    TEXT NOT NULL REFERENCES tracker_imports(id) ON DELETE CASCADE,
  position     INTEGER NOT NULL,
  external_id  TEXT NOT NULL,
  external_key TEXT NOT NULL,
  state_name   TEXT NOT NULL DEFAULT '',
  attachments  INTEGER NOT NULL DEFAULT 0,
  status       TEXT NOT NULL CHECK (status IN ('pending', 'imported', 'existing', 'deleted', 'skipped')),
  reason       TEXT NOT NULL DEFAULT '',
  failures     INTEGER NOT NULL DEFAULT 0, -- how often its reading used up a message's retries
  PRIMARY KEY (import_id, external_id)
) STRICT;
CREATE INDEX tracker_import_items_work ON tracker_import_items(import_id, status, position);
