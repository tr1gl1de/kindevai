-- orchestrator (KIN-572): the task an action created, and a platform message as a code with parameters (JSON) next to its
-- text. Rows written before have none of them: such a message shows its text.
ALTER TABLE orchestrator_actions ADD COLUMN task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE orchestrator_messages ADD COLUMN code TEXT NOT NULL DEFAULT '';
ALTER TABLE orchestrator_messages ADD COLUMN params TEXT NOT NULL DEFAULT '';
