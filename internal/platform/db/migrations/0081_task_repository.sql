-- KIN-325: the repository a person chose for a task or a card ("owner/name"; '' = none: planning starts in the project's main
-- repository). A plan may still touch any repository of the project.
ALTER TABLE tasks ADD COLUMN repository TEXT NOT NULL DEFAULT '';
ALTER TABLE tracker_issues ADD COLUMN repository TEXT NOT NULL DEFAULT '';
-- The repository whose checkout a planner or chat run works in: its CLI session can only be continued there.
ALTER TABLE planning_runs ADD COLUMN repository TEXT NOT NULL DEFAULT '';
