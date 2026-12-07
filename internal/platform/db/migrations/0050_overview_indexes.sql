-- insights (KIN-158): the Overview reads a period of each visible project's tasks and merges. Completions and
-- failures by state and last change, agent time by last change, merged pull requests by merge time.
CREATE INDEX tasks_project_state_updated ON tasks(project_id, state, updated_at);
CREATE INDEX tasks_project_updated ON tasks(project_id, updated_at);
CREATE INDEX change_set_artifacts_merged ON change_set_artifacts(merge_state, updated_at);
