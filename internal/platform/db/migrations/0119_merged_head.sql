-- KIN-611: the commit a pull request was merged at on GitHub when it is not the one the platform checked (head_sha)
ALTER TABLE change_set_artifacts ADD COLUMN merged_head TEXT NOT NULL DEFAULT '';
