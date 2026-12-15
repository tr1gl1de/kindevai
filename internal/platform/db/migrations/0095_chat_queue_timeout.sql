-- workflow context (KIN-419): a task chat turn no runner took within the queue timeout FAILS with why it waited, so an
-- abandoned turn never holds the task's chat. Set with the discussion limits (default 1 hour).
ALTER TABLE plan_discussion_settings ADD COLUMN chat_queue_timeout_seconds INTEGER NOT NULL DEFAULT 3600;
