package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// The YouTrack projects the token can see (KIN-321).

// YouTrackProjectList loads the state of the stored list; zero when nothing was ever read.
func (r *Repository) YouTrackProjectList(ctx context.Context) (domain.YouTrackProjectList, error) {
	var l domain.YouTrackProjectList
	var status string
	var requested, checked, read sql.NullString
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT check_status, check_id, check_code, check_detail, check_requested_at,
		checked_at, read_at, truncated FROM youtrack_project_list WHERE id = 1`).Scan(&status, &l.Check.ID, &l.Check.Code,
		&l.Check.Detail, &requested, &checked, &read, &l.Truncated)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.YouTrackProjectList{Check: domain.Check{Status: domain.CheckNone}}, nil
	}
	l.Check.Status = domain.CheckStatus(status)
	if err == nil {
		l.Check.RequestedAt, err = parseNullTS(requested)
	}
	if err == nil {
		l.Check.CheckedAt, err = parseNullTS(checked)
	}
	if err == nil {
		l.ReadAt, err = parseNullTS(read)
	}
	if err != nil {
		return domain.YouTrackProjectList{}, fmt.Errorf("reading the youtrack project list: %w", err)
	}
	return l, nil
}

// SaveYouTrackProjectList stores the state of the list; the projects stay.
func (r *Repository) SaveYouTrackProjectList(ctx context.Context, l domain.YouTrackProjectList) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO youtrack_project_list(id, check_status, check_id, check_code, check_detail,
		check_requested_at, checked_at, read_at, truncated) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET check_status = excluded.check_status, check_id = excluded.check_id,
		check_code = excluded.check_code, check_detail = excluded.check_detail, check_requested_at = excluded.check_requested_at,
		checked_at = excluded.checked_at, read_at = excluded.read_at, truncated = excluded.truncated`,
		string(l.Check.Status), l.Check.ID, l.Check.Code, l.Check.Detail, nullTS(l.Check.RequestedAt), nullTS(l.Check.CheckedAt),
		nullTS(l.ReadAt), l.Truncated)
	if err != nil {
		return fmt.Errorf("saving the youtrack project list: %w", err)
	}
	return nil
}

// ReplaceYouTrackProjects stores ps instead of the projects known before.
func (r *Repository) ReplaceYouTrackProjects(ctx context.Context, ps []domain.YouTrackProject) error {
	if _, err := r.conn(ctx).ExecContext(ctx, "DELETE FROM youtrack_projects"); err != nil {
		return fmt.Errorf("replacing youtrack projects: %w", err)
	}
	for _, p := range ps {
		if _, err := r.conn(ctx).ExecContext(ctx, "INSERT INTO youtrack_projects(id, short_name, name, archived) VALUES (?, ?, ?, ?)",
			p.ID, p.ShortName, p.Name, p.Archived); err != nil {
			return fmt.Errorf("storing youtrack project: %w", err)
		}
	}
	return nil
}

// ClearYouTrackProjects forgets the list and its state.
func (r *Repository) ClearYouTrackProjects(ctx context.Context) error {
	for _, q := range []string{"DELETE FROM youtrack_projects", "DELETE FROM youtrack_project_list"} {
		if _, err := r.conn(ctx).ExecContext(ctx, q); err != nil {
			return fmt.Errorf("clearing youtrack projects: %w", err)
		}
	}
	return nil
}

// YouTrackProjects lists the stored projects, the active ones first, by name.
func (r *Repository) YouTrackProjects(ctx context.Context) ([]domain.YouTrackProject, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT id, short_name, name, archived FROM youtrack_projects ORDER BY archived, name COLLATE NOCASE, short_name")
	if err != nil {
		return nil, fmt.Errorf("listing youtrack projects: %w", err)
	}
	defer rows.Close()
	out := []domain.YouTrackProject{}
	for rows.Next() {
		var p domain.YouTrackProject
		if err := rows.Scan(&p.ID, &p.ShortName, &p.Name, &p.Archived); err != nil {
			return nil, fmt.Errorf("listing youtrack projects: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing youtrack projects: %w", err)
	}
	return out, nil
}

// HasYouTrackProject reports whether the stored list has the short name.
func (r *Repository) HasYouTrackProject(ctx context.Context, shortName string) (bool, error) {
	var ok bool
	if err := r.conn(ctx).QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM youtrack_projects WHERE short_name = ?)", shortName).Scan(&ok); err != nil {
		return false, fmt.Errorf("looking up youtrack project: %w", err)
	}
	return ok, nil
}

// YouTrackBindings maps every linked short name to its project.
func (r *Repository) YouTrackBindings(ctx context.Context) (map[string]string, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT short_name, project_id FROM project_youtrack")
	if err != nil {
		return nil, fmt.Errorf("listing youtrack bindings: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var sn, id string
		if err := rows.Scan(&sn, &id); err != nil {
			return nil, fmt.Errorf("listing youtrack bindings: %w", err)
		}
		out[sn] = id
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing youtrack bindings: %w", err)
	}
	return out, nil
}
