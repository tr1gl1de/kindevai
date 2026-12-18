-- workflow context (KIN-430): a plan discussion message and a note to the agent come with the request key of the draft
-- they were written in (KIN-397), so a retry after a lost answer gets the first one back instead of a second. A key is
-- unique per task and author while it counts (24 hours; then the application sets it NULL).
ALTER TABLE plan_discussion_messages ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX plan_discussion_messages_request_key ON plan_discussion_messages(task_id, author, request_key)
  WHERE request_key IS NOT NULL;

ALTER TABLE agent_notes ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX agent_notes_request_key ON agent_notes(task_id, author, request_key)
  WHERE request_key IS NOT NULL;
