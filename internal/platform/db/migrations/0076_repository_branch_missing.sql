-- integrations context (KIN-282): the last read from GitHub found no integration branch. Agents' work starts from that
-- branch and goes back into it, so the setup guide says so before the first task fails on it.
ALTER TABLE project_repositories ADD COLUMN gh_branch_missing INTEGER NOT NULL DEFAULT 0 CHECK (gh_branch_missing IN (0, 1));
