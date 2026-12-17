-- migrate: foreign-keys-off
-- workflow context (KIN-480): the agent's decision requests. A step whose agent asked the owner for a decision WAITs
-- with reason 'decision'; SQLite cannot change a CHECK in place, so workflow_steps is rebuilt (12-step procedure,
-- foreign keys off for this migration; every column, index and the fence trigger recreated, step_attempts keeps
-- pointing at it by name). An attempt keeps the checked request (JSON) or why it was refused.
CREATE TABLE workflow_steps_new (
  id               TEXT PRIMARY KEY,
  execution_id     TEXT NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
  position         INTEGER NOT NULL,
  step_key         TEXT NOT NULL,
  title            TEXT NOT NULL,
  repository       TEXT NOT NULL,
  depends_on       TEXT NOT NULL DEFAULT '[]',
  state            TEXT NOT NULL CHECK (state IN ('PENDING', 'READY', 'CLAIMED', 'RUNNING', 'SUCCEEDED', 'WAITING',
                                                  'FAILED', 'CANCELLED')),
  wait_reason      TEXT CHECK (wait_reason IN ('network', 'runner', 'approval', 'cli_limit', 'agent', 'decision')),
  reason           TEXT NOT NULL DEFAULT '',
  fence            INTEGER NOT NULL DEFAULT 0 CHECK (fence >= 0),
  runner_id        TEXT,
  lease_expires_at TEXT,
  agent            TEXT NOT NULL DEFAULT '',
  model            TEXT NOT NULL DEFAULT '',
  wait_until       TEXT,
  network_holds    INTEGER NOT NULL DEFAULT 0 CHECK (network_holds >= 0),
  review           INTEGER NOT NULL DEFAULT 0 CHECK (review IN (0, 1)),
  review_round     INTEGER NOT NULL DEFAULT 0 CHECK (review_round >= 0),
  pinned_runner    TEXT NOT NULL DEFAULT '',
  test_command     TEXT NOT NULL DEFAULT '',
  attempt_base     INTEGER NOT NULL DEFAULT 0 CHECK (attempt_base >= 0),
  phase            TEXT NOT NULL DEFAULT '' CHECK (phase IN ('', 'review', 'publish')),
  ci_round         INTEGER NOT NULL DEFAULT 0 CHECK (ci_round >= 0),
  ci_feedback      TEXT NOT NULL DEFAULT '',
  conflict_round   INTEGER NOT NULL DEFAULT 0,
  resolving        INTEGER NOT NULL DEFAULT 0,
  resolve_from     INTEGER NOT NULL DEFAULT 0,
  conflicts        TEXT    NOT NULL DEFAULT '[]',
  conflict_stop    TEXT    NOT NULL DEFAULT '',
  conflict_allowed INTEGER NOT NULL DEFAULT 0,
  conflict_beyond  INTEGER NOT NULL DEFAULT 0,
  resolved         TEXT    NOT NULL DEFAULT '',
  UNIQUE (execution_id, step_key),
  UNIQUE (execution_id, position),
  CHECK ((state = 'WAITING') = (wait_reason IS NOT NULL)),
  CHECK (state NOT IN ('CLAIMED', 'RUNNING') OR (runner_id IS NOT NULL AND lease_expires_at IS NOT NULL))
) STRICT;
INSERT INTO workflow_steps_new (id, execution_id, position, step_key, title, repository, depends_on, state, wait_reason,
  reason, fence, runner_id, lease_expires_at, agent, model, wait_until, network_holds, review, review_round,
  pinned_runner, test_command, attempt_base, phase, ci_round, ci_feedback, conflict_round, resolving, resolve_from,
  conflicts, conflict_stop, conflict_allowed, conflict_beyond, resolved)
  SELECT id, execution_id, position, step_key, title, repository, depends_on, state, wait_reason,
  reason, fence, runner_id, lease_expires_at, agent, model, wait_until, network_holds, review, review_round,
  pinned_runner, test_command, attempt_base, phase, ci_round, ci_feedback, conflict_round, resolving, resolve_from,
  conflicts, conflict_stop, conflict_allowed, conflict_beyond, resolved FROM workflow_steps;
DROP TABLE workflow_steps;
ALTER TABLE workflow_steps_new RENAME TO workflow_steps;
CREATE INDEX workflow_steps_lease ON workflow_steps(lease_expires_at) WHERE lease_expires_at IS NOT NULL;
CREATE INDEX workflow_steps_runner_state ON workflow_steps(runner_id, state) WHERE runner_id IS NOT NULL;
CREATE INDEX workflow_steps_pinned ON workflow_steps(pinned_runner) WHERE pinned_runner != '';
CREATE TRIGGER workflow_steps_fence_monotonic BEFORE UPDATE OF fence ON workflow_steps
WHEN NEW.fence < OLD.fence
BEGIN
  SELECT RAISE(ABORT, 'fencing token must not decrease');
END;

ALTER TABLE step_attempts ADD COLUMN decision TEXT NOT NULL DEFAULT '';
ALTER TABLE step_attempts ADD COLUMN decision_error TEXT NOT NULL DEFAULT '';

-- One row per request (= per attempt that asked): open until the owner answers (answer = an offered option id), it
-- expires (expires_at) or its step stops waiting (cancelled). resumed_fence is the claim that carried the answer.
-- The question and options are the agent's text (masked, bounded by the workflow domain); the run's ids are as the
-- Control Plane knows them.
CREATE TABLE decision_requests (
  id            TEXT PRIMARY KEY,
  task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  project_id    TEXT NOT NULL,
  execution_id  TEXT NOT NULL,
  step_id       TEXT NOT NULL,
  step_key      TEXT NOT NULL,
  fence         INTEGER NOT NULL CHECK (fence >= 1),
  runner_id     TEXT NOT NULL,
  agent         TEXT NOT NULL DEFAULT '',
  session       TEXT NOT NULL DEFAULT '',
  kind          TEXT NOT NULL CHECK (kind IN ('choice', 'confirm')),
  question      TEXT NOT NULL,
  options       TEXT NOT NULL,
  recommended   TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL CHECK (state IN ('open', 'answered', 'expired', 'cancelled')),
  answer        TEXT NOT NULL DEFAULT '',
  answered_by   TEXT NOT NULL DEFAULT '',
  reason        TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL,
  expires_at    TEXT NOT NULL,
  closed_at     TEXT,
  resumed_fence INTEGER NOT NULL DEFAULT 0 CHECK (resumed_fence >= 0),
  UNIQUE (step_id, fence),
  CHECK ((state = 'answered') = (answer != ''))
) STRICT;
CREATE UNIQUE INDEX decision_requests_one_open ON decision_requests(step_id) WHERE state = 'open';
CREATE INDEX decision_requests_task ON decision_requests(task_id, created_at);
CREATE INDEX decision_requests_expiry ON decision_requests(expires_at) WHERE state = 'open';
