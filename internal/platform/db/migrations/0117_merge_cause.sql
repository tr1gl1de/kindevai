ALTER TABLE change_set_artifacts ADD COLUMN merge_cause TEXT NOT NULL DEFAULT ''; -- KIN-528: the typed cause of a refused merge
