-- Agent autonomy (KIN-292): open a pull request from the integration branch into main/master after a merge. Off for
-- every existing setting. url is the pull request an action opened or updated.
ALTER TABLE agent_autonomy ADD COLUMN release_pr INTEGER NOT NULL DEFAULT 0 CHECK (release_pr IN (0, 1));
ALTER TABLE agent_autonomy_actions ADD COLUMN url TEXT NOT NULL DEFAULT '';
CREATE INDEX change_set_artifacts_merge_sha ON change_set_artifacts(repository, merge_sha) WHERE merge_sha <> '';
