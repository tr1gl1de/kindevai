-- orchestrator: files sent with a message of a project's chat or of a person's main chat. A row is a stored file under
-- <data>/artifacts/chat-attachments/<session_id>/<id>; message_id is NULL while the upload is its uploader's draft and
-- the message it was sent with afterwards. Rows go with their chat or message (cascade: the history's retention, a
-- deleted project or account); the sweep removes files without a row and drafts never sent. content_type and kind are
-- sniffed from the bytes, never taken from the client; name is a display name, never a path.
CREATE TABLE orchestrator_attachments (
  id           TEXT PRIMARY KEY,
  session_id   TEXT NOT NULL REFERENCES orchestrator_sessions(id) ON DELETE CASCADE,
  message_id   TEXT REFERENCES orchestrator_messages(id) ON DELETE CASCADE,
  uploaded_by  TEXT NOT NULL,
  name         TEXT NOT NULL,
  size         INTEGER NOT NULL CHECK (size > 0),
  content_type TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('image', 'video', 'text', 'document', 'archive')),
  sha256       TEXT NOT NULL,
  created_at   TEXT NOT NULL
) STRICT;
CREATE INDEX orchestrator_attachments_message ON orchestrator_attachments(message_id);
CREATE INDEX orchestrator_attachments_drafts ON orchestrator_attachments(session_id, uploaded_by) WHERE message_id IS NULL;
CREATE INDEX orchestrator_attachments_stale ON orchestrator_attachments(created_at) WHERE message_id IS NULL;
