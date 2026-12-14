-- Agent queues ETA (KIN-243, RFC KB KIN-A-34 §5): the median agent time per phase and CLI reads the succeeded
-- attempts with a complete work period that ended in the last 30 days; this partial index holds only those attempts,
-- ordered by their end, so the read never scans the whole attempt history.
CREATE INDEX step_attempts_samples ON step_attempts(finished_at) WHERE state = 'SUCCEEDED' AND work_incomplete = 0;
