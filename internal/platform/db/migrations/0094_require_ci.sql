-- KIN-436: a repository without any CI is merged like after a green CI once the merge is allowed, unless the project
-- (or the repository) requires CI. The old switch "merge without CI" (merge_without_ci) is replaced by require_ci, off
-- by default. A setting the Owner saved with merge_without_ci off was an explicit "do not merge without CI": it becomes
-- require_ci, so no project's behaviour gets weaker without the Owner knowing. Projects without a stored setting get
-- the new default. merge_without_ci stays as written (NOT require_ci) for older binaries.
ALTER TABLE agent_autonomy ADD COLUMN require_ci INTEGER NOT NULL DEFAULT 0 CHECK (require_ci IN (0, 1));
UPDATE agent_autonomy SET require_ci = 1 WHERE merge_without_ci = 0;
