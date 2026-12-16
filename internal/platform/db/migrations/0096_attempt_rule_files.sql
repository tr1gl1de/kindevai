-- workflow context (KIN-437): the files an attempt's AI CLI loaded as rules (the repository's and the runner machine's
-- memory, rules, skills, settings and MCP configuration): JSON {"files":[{source,kind,path,sha256}],"more":n}, names and
-- hashes only, never the content. '' for attempts before it and for the mock agent.
ALTER TABLE step_attempts ADD COLUMN agent_rules TEXT NOT NULL DEFAULT '';
