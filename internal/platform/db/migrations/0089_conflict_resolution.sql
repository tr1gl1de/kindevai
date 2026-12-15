-- workflow context (KIN-389): conflict resolution rounds of a step (the agent merges the integration branch into its
-- work branch and resolves the conflicts) and how a resolving attempt's merge ended. Additive: existing rows had none.
ALTER TABLE workflow_steps ADD COLUMN conflict_round   INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN resolving        INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN resolve_from     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN conflicts        TEXT    NOT NULL DEFAULT '[]'; -- JSON array of paths
ALTER TABLE workflow_steps ADD COLUMN conflict_stop    TEXT    NOT NULL DEFAULT '';   -- why the latest round stopped
ALTER TABLE workflow_steps ADD COLUMN conflict_allowed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN conflict_beyond  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE workflow_steps ADD COLUMN resolved         TEXT    NOT NULL DEFAULT '';   -- JSON: the latest resolution's account
ALTER TABLE step_attempts  ADD COLUMN merged_into      TEXT    NOT NULL DEFAULT '';
ALTER TABLE step_attempts  ADD COLUMN unresolved       TEXT    NOT NULL DEFAULT '[]'; -- JSON array of paths

-- approvals context (KIN-389): the Owner's approval of a conflict resolution before its merge into dev. Stored as an
-- integrate_dev approval of the step (reason 'plan' in the old CHECK) with conflict_round >= 1; resolution_json is
-- what the approval view shows in plain words: {repository, summary, tests, reviewed, beyond}.
ALTER TABLE approvals ADD COLUMN conflict_round  INTEGER NOT NULL DEFAULT 0;
ALTER TABLE approvals ADD COLUMN resolution_json TEXT    NOT NULL DEFAULT '{}';

-- workflow context (KIN-389): a system message of a task's conversation about the task itself (the agent resolved a
-- merge conflict, or stopped and asks a person) carries what the UI words in the reader's language.
ALTER TABLE plan_discussion_messages ADD COLUMN details_json TEXT NOT NULL DEFAULT '{}';
