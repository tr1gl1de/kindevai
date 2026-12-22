-- orchestrator context (KIN-580): a typed chat message comes with the request key of the draft it was written in
-- (KIN-397), so a retry after a lost answer or a reload gets the first one back instead of a second. A key is unique per
-- project and author while it counts (24 hours; then the application sets it NULL).
ALTER TABLE orchestrator_messages ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX orchestrator_messages_request_key ON orchestrator_messages(project_id, author_id, request_key)
  WHERE request_key IS NOT NULL;
