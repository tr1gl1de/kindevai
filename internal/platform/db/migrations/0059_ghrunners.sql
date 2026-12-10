-- ghrunners context (KIN-214, KB KIN-A-30 §5/§6.1/§11/§16, RFC KIN-A-31 §6): GitHub Actions self-hosted runners
-- deployed on nodes (enrolled runners started with --ci-workloads). Additive: new tables only.
--
-- ghrunner_nodes: per node the generation of the last workloads.apply sent (it grows with every desired change, so
-- stale commands and reports lose), the newest generation the agent reported, its refusal, the CI budget and the
-- node's resource policy (protocol.ResourcePolicy JSON; NULL = the defaults of KIN-A-30 §9.3).
CREATE TABLE ghrunner_nodes (
  node_id             TEXT PRIMARY KEY REFERENCES runners(id) ON DELETE CASCADE,
  generation          INTEGER NOT NULL DEFAULT 0,
  reported_generation INTEGER NOT NULL DEFAULT 0,
  refused             TEXT,
  budget_cpu_millis   INTEGER NOT NULL DEFAULT 0,
  budget_memory_bytes INTEGER NOT NULL DEFAULT 0,
  policy              TEXT,
  policy_updated_by   TEXT,
  policy_updated_at   TEXT,
  status_at           TEXT
) STRICT;

-- ghrunner_repos: the repositories the GitHub App can reach, refreshed by the 5-minute sync and keyed by GitHub's
-- stable repository id (a rename updates full_name). gone = 1: missing from the last listing (deleted, transferred
-- away or access removed); the row stays so its runners keep their binding.
CREATE TABLE ghrunner_repos (
  repo_id         INTEGER PRIMARY KEY,
  installation_id INTEGER NOT NULL,
  full_name       TEXT NOT NULL,
  private         INTEGER NOT NULL DEFAULT 0,
  archived        INTEGER NOT NULL DEFAULT 0,
  gone            INTEGER NOT NULL DEFAULT 0,
  synced_at       TEXT NOT NULL
) STRICT;

-- ghrunners: one runner's desired spec (what workloads.apply carries), its GitHub registration, the in-flight
-- operation that locks it (op_*; a second conflicting operation is refused) and its actual state as last reported
-- (the RFC's ghrunner_status, kept on the same row: one aggregate, one write). No token is ever stored.
CREATE TABLE ghrunners (
  id                  TEXT PRIMARY KEY,
  -- RESTRICT: a node's runners leave through the remove flow (GitHub deregistration, audit), never silently.
  node_id             TEXT NOT NULL REFERENCES runners(id) ON DELETE RESTRICT,
  repo_id             INTEGER NOT NULL,
  installation_id     INTEGER NOT NULL,
  repo_full_name      TEXT NOT NULL,
  repo_gone           INTEGER NOT NULL DEFAULT 0,
  name                TEXT NOT NULL UNIQUE,
  labels              TEXT NOT NULL, -- JSON array
  image               TEXT NOT NULL,
  docker_mode         TEXT NOT NULL DEFAULT '',
  sidecar_image       TEXT NOT NULL DEFAULT '',
  trusted_host_socket INTEGER NOT NULL DEFAULT 0,
  cpu_millis          INTEGER NOT NULL,
  memory_bytes        INTEGER NOT NULL,
  swap_bytes          INTEGER NOT NULL DEFAULT 0,
  cpu_weight          INTEGER NOT NULL DEFAULT 0,
  priority            INTEGER NOT NULL,
  drain_timeout_sec   INTEGER NOT NULL DEFAULT 0,
  desired             TEXT NOT NULL CHECK (desired IN ('enabled', 'disabled', 'removed')),
  manual_off          INTEGER NOT NULL DEFAULT 0,
  removed_generation  INTEGER NOT NULL DEFAULT 0,
  github_runner_id    INTEGER NOT NULL DEFAULT 0,
  registration        TEXT NOT NULL CHECK (registration IN ('pending', 'registered', 'lost')),
  op_id               TEXT,
  op_kind             TEXT,
  op_at               TEXT,
  actual              TEXT NOT NULL,
  reason              TEXT NOT NULL DEFAULT '',
  reason_detail       TEXT NOT NULL DEFAULT '',
  changed_at          TEXT,
  reported_at         TEXT,
  usage               TEXT,
  created_by          TEXT NOT NULL,
  created_at          TEXT NOT NULL,
  updated_at          TEXT NOT NULL
) STRICT;
CREATE INDEX ghrunners_node ON ghrunners(node_id);
CREATE INDEX ghrunners_repo ON ghrunners(repo_id);

-- ghrunner_decisions: the Resource Governor's decisions as the agent reported them (runner.workloads.status),
-- idempotent on (node, decision id); kept 30 days.
CREATE TABLE ghrunner_decisions (
  node_id     TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
  decision_id TEXT NOT NULL,
  runner_id   TEXT NOT NULL DEFAULT '',
  at          TEXT NOT NULL, -- the agent's clock
  action      TEXT NOT NULL,
  reason      TEXT NOT NULL,
  detail      TEXT NOT NULL DEFAULT '',
  received_at TEXT NOT NULL,
  PRIMARY KEY (node_id, decision_id)
) STRICT;
CREATE INDEX ghrunner_decisions_received ON ghrunner_decisions(received_at);
