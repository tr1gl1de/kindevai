-- projects context (KIN-384): whether a project's members may start agents. No row, or enabled NULL: a project from before
-- the setting nobody decided about; its members keep exactly the rights they had. New projects get a row with enabled 1.
CREATE TABLE project_member_starts (
  project_id       TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  enabled          INTEGER CHECK (enabled IN (0, 1)),
  set_by_id        TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by           TEXT NOT NULL DEFAULT '', -- login at that time
  set_at           TEXT NOT NULL DEFAULT '',
  notice_dismissed INTEGER NOT NULL DEFAULT 0 CHECK (notice_dismissed IN (0, 1))
) STRICT;

-- approvals context (KIN-384): the task was started or re-planned by a member, so the Owner decides its start and its merge
-- whatever the project's autonomy and the risk policy say. user_id NULL: the account is gone.
CREATE TABLE agent_autonomy_member_tasks (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
  user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  login   TEXT NOT NULL, -- at that time
  at      TEXT NOT NULL
) STRICT;

-- A row lets the project's autonomy and risk policy answer for members' tasks as for anybody's.
CREATE TABLE agent_autonomy_member_permits (
  project_id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
  set_by_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
  set_by     TEXT NOT NULL,
  set_at     TEXT NOT NULL
) STRICT;

-- Members' tagged YouTrack issues could already be planned automatically: what is unfinished follows the new rule too.
INSERT INTO agent_autonomy_member_tasks(task_id, user_id, login, at)
SELECT t.id, u.id, u.login, t.created_at FROM tasks t
JOIN users u ON u.id = t.created_by
WHERE u.platform_role <> 'owner' AND t.state NOT IN ('COMPLETED', 'CANCELLED')
  AND NOT EXISTS (SELECT 1 FROM project_memberships m WHERE m.project_id = t.project_id AND m.user_id = u.id
                  AND m.role = 'project_admin');
