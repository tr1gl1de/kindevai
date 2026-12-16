-- workflow context (KIN-421): a task chat answer whose CLI could not resume the session it was given (the runner had
-- lost it) and answered in a fresh one says so, so the chat tells the reader the agent started anew.
ALTER TABLE task_chat_messages ADD COLUMN fresh_session INTEGER NOT NULL DEFAULT 0 CHECK (fresh_session IN (0, 1));
