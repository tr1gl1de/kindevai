-- integrations context (KIN-323): what a repository is in its project, so that people and the planner can tell 5-20 of them
-- apart. description is the Owner's own text (NULL: GitHub's is shown); gh_description is GitHub's, as last read.
ALTER TABLE project_repositories ADD COLUMN role TEXT NOT NULL DEFAULT '';
ALTER TABLE project_repositories ADD COLUMN description TEXT;
ALTER TABLE project_repositories ADD COLUMN gh_description TEXT NOT NULL DEFAULT '';
-- The repository planning starts in when a task names none: at most one per project.
ALTER TABLE project_repositories ADD COLUMN is_main INTEGER NOT NULL DEFAULT 0 CHECK (is_main IN (0, 1));
CREATE UNIQUE INDEX project_repositories_main ON project_repositories(project_id) WHERE is_main = 1;
