-- workflow context (KIN-123): plan chat attachments. A row is a stored file under <data>/artifacts/attachments/
-- <task_id>/<id>; message_id is NULL while the upload is its uploader's draft and the message it was sent with
-- afterwards. Rows go with their task or message (cascade); the attachment sweep removes files without a row and
-- drafts never sent. content_type and kind are sniffed from the bytes, never taken from the client.
CREATE TABLE plan_discussion_attachments (
  id           TEXT PRIMARY KEY,
  task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  message_id   TEXT REFERENCES plan_discussion_messages(id) ON DELETE CASCADE,
  uploaded_by  TEXT NOT NULL,
  name         TEXT NOT NULL,
  size         INTEGER NOT NULL CHECK (size > 0),
  content_type TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('image', 'video', 'text', 'document', 'archive')),
  sha256       TEXT NOT NULL,
  created_at   TEXT NOT NULL
) STRICT;
CREATE INDEX plan_discussion_attachments_message ON plan_discussion_attachments(message_id);
CREATE INDEX plan_discussion_attachments_task ON plan_discussion_attachments(task_id, created_at);
CREATE INDEX plan_discussion_attachments_stale ON plan_discussion_attachments(created_at) WHERE message_id IS NULL;
