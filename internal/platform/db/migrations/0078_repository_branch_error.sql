-- integrations context (KIN-308): why the integration branch the Owner asked the platform to create could not be created
-- ("" when nothing failed); the next read that finds the branch, or another try, clears it.
ALTER TABLE project_repositories ADD COLUMN gh_branch_error TEXT NOT NULL DEFAULT '';
