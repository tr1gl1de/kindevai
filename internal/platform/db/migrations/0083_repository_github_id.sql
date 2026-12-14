-- KIN-362: GitHub's own id of the repository, so that another one that took its old name is never taken for it; 0: not read yet.
ALTER TABLE project_repositories ADD COLUMN gh_repo_id INTEGER NOT NULL DEFAULT 0;
