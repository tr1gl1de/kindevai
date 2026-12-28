-- workflow (KIN-707): a report has a part per repository of its project, written one after another by runs of their own.
-- parts_json holds them in order with how each ended and what it spent; '[]' until the first run plans them. A report that
-- runs right now covers one repository, as it was asked to.
ALTER TABLE project_reports ADD COLUMN parts_json TEXT NOT NULL DEFAULT '[]';
UPDATE project_reports SET parts_json = '[{}]' WHERE state = 'running';

-- What a report saved so far is kept by repository: two parts may both have a logic.md.
CREATE TABLE project_report_documents_new (
  report_id  TEXT NOT NULL REFERENCES project_reports(id) ON DELETE CASCADE,
  repository TEXT NOT NULL,  -- owner/name; '' for a report from before the parts
  name       TEXT NOT NULL,
  content    TEXT NOT NULL,
  PRIMARY KEY (report_id, repository, name)
) STRICT;
INSERT INTO project_report_documents_new(report_id, repository, name, content)
  SELECT report_id, '', name, content FROM project_report_documents;
DROP TABLE project_report_documents;
ALTER TABLE project_report_documents_new RENAME TO project_report_documents;
