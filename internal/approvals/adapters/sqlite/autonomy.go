package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

var _ app.AutonomyStore = (*Repository)(nil)

// Autonomy loads the project's autonomy settings (KIN-291); the zero value when it has none.
func (r *Repository) Autonomy(ctx context.Context, projectID string) (domain.ProjectAutonomy, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT repository, start, merge, require_ci, release_pr, bypass_permissions, auto_decide, COALESCE(set_by_id, ''), set_by, set_at
		FROM agent_autonomy WHERE project_id = ?`, projectID)
	if err != nil {
		return domain.ProjectAutonomy{}, fmt.Errorf("reading agent autonomy: %w", err)
	}
	defer rows.Close()
	out := domain.ProjectAutonomy{Repositories: map[string]domain.AutonomySetting{}}
	for rows.Next() {
		var repo, at string
		var s domain.AutonomySetting
		if err := rows.Scan(&repo, &s.Start, &s.Merge, &s.RequireCI, &s.ReleasePR, &s.Bypass, &s.AutoDecide, &s.ByID, &s.By, &at); err != nil {
			return domain.ProjectAutonomy{}, fmt.Errorf("reading agent autonomy: %w", err)
		}
		if s.At, err = time.Parse(tsFormat, at); err != nil {
			return domain.ProjectAutonomy{}, fmt.Errorf("agent autonomy time: %w", err)
		}
		if repo == "" {
			out.Project = s
		} else {
			out.Repositories[repo] = s
		}
	}
	return out, rows.Err()
}

// SaveAutonomy replaces the project's autonomy settings. merge_without_ci is legacy and write-only (KIN-436): it gets
// NOT require_ci so that a rollback to a binary before migration 0094 keeps the Owner's choice; nothing reads it.
func (r *Repository) SaveAutonomy(ctx context.Context, projectID string, a domain.ProjectAutonomy) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM agent_autonomy WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	put := func(repo string, s domain.AutonomySetting) error {
		_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy(project_id, repository, start, merge, require_ci,
			merge_without_ci, release_pr, bypass_permissions, auto_decide, set_by_id, set_by, set_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, repo, s.Start, s.Merge, s.RequireCI, !s.RequireCI, s.ReleasePR, s.Bypass, s.AutoDecide,
			nullStr(s.ByID), s.By, ts(s.At))
		return err
	}
	if !a.Project.At.IsZero() {
		if err := put("", a.Project); err != nil {
			return err
		}
	}
	for repo, s := range a.Repositories {
		if err := put(domain.RepositoryKey(repo), s); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) hold(ctx context.Context, query, id string) (*domain.Hold, error) {
	var h domain.Hold
	var at string
	err := r.conn(ctx).QueryRowContext(ctx, query, id).Scan(&h.ByID, &h.By, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if h.At, err = time.Parse(tsFormat, at); err != nil {
		return nil, err
	}
	return &h, nil
}

// Pause is the project's pause, nil when it is not paused.
func (r *Repository) Pause(ctx context.Context, projectID string) (*domain.Hold, error) {
	return r.hold(ctx, `SELECT COALESCE(set_by_id, ''), set_by, set_at FROM agent_autonomy_pauses WHERE project_id = ?`, projectID)
}

// SetPause pauses the project, or resumes it with nil.
func (r *Repository) SetPause(ctx context.Context, projectID string, h *domain.Hold) error {
	if h == nil {
		_, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM agent_autonomy_pauses WHERE project_id = ?`, projectID)
		return err
	}
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy_pauses(project_id, set_by_id, set_by, set_at)
		VALUES (?, ?, ?, ?)`, projectID, nullStr(h.ByID), h.By, ts(h.At))
	return err
}

// AskMe is the task's "ask me on this one", nil when the project's setting applies.
func (r *Repository) AskMe(ctx context.Context, taskID string) (*domain.Hold, error) {
	return r.hold(ctx, `SELECT COALESCE(set_by_id, ''), set_by, set_at FROM agent_autonomy_tasks WHERE task_id = ?`, taskID)
}

// SetAskMe sets the task's "ask me on this one", or clears it with nil.
func (r *Repository) SetAskMe(ctx context.Context, taskID string, h *domain.Hold) error {
	if h == nil {
		_, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM agent_autonomy_tasks WHERE task_id = ?`, taskID)
		return err
	}
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy_tasks(task_id, set_by_id, set_by, set_at)
		VALUES (?, ?, ?, ?)`, taskID, nullStr(h.ByID), h.By, ts(h.At))
	return err
}

// MemberTask is the member who started the task (KIN-384), nil when none did.
func (r *Repository) MemberTask(ctx context.Context, taskID string) (*domain.Hold, error) {
	return r.hold(ctx, `SELECT COALESCE(user_id, ''), login, at FROM agent_autonomy_member_tasks WHERE task_id = ?`, taskID)
}

// SetMemberTask remembers the member who started the task last.
func (r *Repository) SetMemberTask(ctx context.Context, taskID string, h domain.Hold) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy_member_tasks(task_id, user_id, login, at)
		VALUES (?, (SELECT id FROM users WHERE id = ?), ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET user_id = excluded.user_id, login = excluded.login, at = excluded.at`,
		taskID, h.ByID, h.By, ts(h.At))
	return err
}

// MemberTasks are the tasks among taskIDs a member started.
func (r *Repository) MemberTasks(ctx context.Context, taskIDs []string) (map[string]domain.Hold, error) {
	ids, err := json.Marshal(taskIDs)
	if err != nil {
		return nil, err
	}
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT task_id, COALESCE(user_id, ''), login, at FROM agent_autonomy_member_tasks
		WHERE task_id IN (SELECT value FROM json_each(?))`, string(ids))
	if err != nil {
		return nil, fmt.Errorf("reading members' tasks: %w", err)
	}
	defer rows.Close()
	out := map[string]domain.Hold{}
	for rows.Next() {
		var id, at string
		var h domain.Hold
		if err := rows.Scan(&id, &h.ByID, &h.By, &at); err != nil {
			return nil, fmt.Errorf("reading members' tasks: %w", err)
		}
		if h.At, err = time.Parse(tsFormat, at); err != nil {
			return nil, err
		}
		out[id] = h
	}
	return out, rows.Err()
}

// MemberPermit is the project's permit for members' tasks, nil when the Owner is asked about them.
func (r *Repository) MemberPermit(ctx context.Context, projectID string) (*domain.Hold, error) {
	return r.hold(ctx, `SELECT COALESCE(set_by_id, ''), set_by, set_at FROM agent_autonomy_member_permits WHERE project_id = ?`, projectID)
}

// SetMemberPermit sets the project's permit, or clears it with nil.
func (r *Repository) SetMemberPermit(ctx context.Context, projectID string, h *domain.Hold) error {
	if h == nil {
		_, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM agent_autonomy_member_permits WHERE project_id = ?`, projectID)
		return err
	}
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy_member_permits(project_id, set_by_id, set_by, set_at)
		VALUES (?, ?, ?, ?) ON CONFLICT(project_id) DO UPDATE SET set_by_id = excluded.set_by_id, set_by = excluded.set_by,
		set_at = excluded.set_at`, projectID, nullStr(h.ByID), h.By, ts(h.At))
	return err
}

// AddAutoAction stores an automatic action; the same one again is ignored.
func (r *Repository) AddAutoAction(ctx context.Context, a domain.AutoActionRecord) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO agent_autonomy_actions(id, project_id, task_id, plan_revision, action,
		repository, head_sha, url, enabled_by, enabled_at, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, plan_revision, action, repository, head_sha) DO NOTHING`, a.ID, a.ProjectID, a.TaskID, a.Revision,
		string(a.Action), a.Repository, a.Head, a.URL, a.EnabledBy, ts(a.EnabledAt), ts(a.At))
	return err
}

// AutoActions lists the task's automatic actions, oldest first.
func (r *Repository) AutoActions(ctx context.Context, taskID string) ([]domain.AutoActionRecord, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT id, project_id, task_id, plan_revision, action, repository, head_sha,
		url, enabled_by, enabled_at, at FROM agent_autonomy_actions WHERE task_id = ? ORDER BY at, rowid`, taskID)
	if err != nil {
		return nil, fmt.Errorf("reading automatic actions: %w", err)
	}
	defer rows.Close()
	var out []domain.AutoActionRecord
	for rows.Next() {
		var a domain.AutoActionRecord
		var enabled, at string
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.TaskID, &a.Revision, &a.Action, &a.Repository, &a.Head, &a.URL, &a.EnabledBy,
			&enabled, &at); err != nil {
			return nil, fmt.Errorf("reading automatic actions: %w", err)
		}
		if a.EnabledAt, err = time.Parse(tsFormat, enabled); err != nil {
			return nil, err
		}
		if a.At, err = time.Parse(tsFormat, at); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
