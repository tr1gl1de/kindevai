-- KIN-397: the key a client gives one "create" submission (the form's draft holds it until the thing exists). A retry
-- whose first answer was lost brings the same key and gets what the first one created. A key is unique per project and
-- creator; it counts for 24 hours (requestkey.Window), after which the application lets go of it (set to NULL).
ALTER TABLE tasks ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX tasks_request_key ON tasks(project_id, created_by, request_key) WHERE request_key IS NOT NULL;
ALTER TABLE tracker_issues ADD COLUMN request_key TEXT;
CREATE UNIQUE INDEX tracker_issues_request_key ON tracker_issues(project_id, created_by, request_key)
  WHERE request_key IS NOT NULL;
