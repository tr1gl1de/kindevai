-- integrations context (KIN-688): the typed links of the copied issues, [{"k": kind, "id": issue}] as seen from the issue,
-- for the counts on boards and lists. An issue that has not changed would never be read again, so every copy starts its pass
-- over; the cards stay while it is under way.
ALTER TABLE youtrack_issues ADD COLUMN links TEXT NOT NULL DEFAULT '[]';
UPDATE youtrack_boards SET cursor = 0, pass_skip = 0, pass_newest = 0;
