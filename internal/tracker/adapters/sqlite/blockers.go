package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

var _ app.BlockerRepository = (*Repository)(nil)

// The cards' part of the blockers read model (KIN-244): three queries whatever the number of cards.

// ProjectKeys implements app.BlockerRepository: only ProjectID, Provider and Key are set.
func (r *Repository) ProjectKeys(ctx context.Context, projectIDs []string) (map[string]domain.Settings, error) {
	out := make(map[string]domain.Settings, len(projectIDs))
	err := chunks(projectIDs, func(part []string) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT project_id, provider, key FROM tracker_settings
			WHERE project_id IN (`+placeholders(len(part))+`)`, anys(part)...)
		if err != nil {
			return fmt.Errorf("loading project keys: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var s domain.Settings
			if err := rows.Scan(&s.ProjectID, &s.Provider, &s.Key); err != nil {
				return err
			}
			out[s.ProjectID] = s
		}
		return rows.Err()
	})
	return out, err
}

// openBlocks: the blocks links of the projects (bind: their ids) between cards that are not done.
const openBlocks = ` FROM tracker_issues f JOIN tracker_links k ON k.from_issue = f.id AND k.kind = 'blocks'
	JOIN tracker_issues t ON t.id = k.to_issue
	JOIN tracker_columns fc ON fc.id = f.column_id JOIN tracker_columns tc ON tc.id = t.column_id
	WHERE fc.category != 'done' AND tc.category != 'done' AND f.project_id IN (`

// OpenBlocks implements app.BlockerRepository.
func (r *Repository) OpenBlocks(ctx context.Context, projectIDs []string) ([]domain.Link, error) {
	var out []domain.Link
	err := chunks(projectIDs, func(part []string) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT k.from_issue, k.to_issue, k.created_by, k.created_at`+openBlocks+
			placeholders(len(part))+`) ORDER BY k.created_at, f.number, t.number`, anys(part)...)
		if err != nil {
			return fmt.Errorf("loading open blocks links: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			l := domain.Link{Kind: domain.LinkBlocks}
			var created string
			if err := rows.Scan(&l.From, &l.To, &l.CreatedBy, &created); err != nil {
				return err
			}
			l.CreatedAt = parseTS(created)
			out = append(out, l)
		}
		return rows.Err()
	})
	return out, err
}

// BlockerCards implements app.BlockerRepository.
func (r *Repository) BlockerCards(ctx context.Context, projectIDs, ids []string) ([]app.BlockerCard, error) {
	var out []app.BlockerCard
	seen := map[string]bool{}
	load := func(where string, args []any) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT c.category, CASE WHEN c.category = 'blocked' THEN
			(SELECT max(e.at) FROM tracker_issue_events e WHERE e.issue_id = i.id AND e.field = 'column') END, `+
			issueCols(false)+` FROM tracker_issues i JOIN tracker_columns c ON c.id = i.column_id WHERE `+where, args...)
		if err != nil {
			return fmt.Errorf("loading blocked cards: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var b app.BlockerCard
			var since sql.NullString
			if b.Issue, err = scanIssue(leading{rows, []any{&b.Category, &since}}); err != nil {
				return fmt.Errorf("loading blocked cards: %w", err)
			}
			if since.Valid {
				b.BlockedSince = parseTS(since.String)
			}
			if !seen[b.ID] {
				seen[b.ID] = true
				out = append(out, b)
			}
		}
		return rows.Err()
	}
	err := chunks(projectIDs, func(part []string) error {
		in := placeholders(len(part))
		return load(`i.project_id IN (`+in+`) AND (c.category = 'blocked' OR i.id IN (SELECT k.from_issue`+openBlocks+in+
			`)) OR i.id IN (SELECT k.to_issue`+openBlocks+in+`)))`, append(append(anys(part), anys(part)...), anys(part)...))
	})
	if err != nil {
		return nil, err
	}
	err = chunks(ids, func(part []string) error {
		return load("i.id IN ("+placeholders(len(part))+")", anys(part))
	})
	return out, err
}

// leading scans extra columns before those of the scan it is given to.
type leading struct {
	row  scanner
	cols []any
}

func (l leading) Scan(dest ...any) error { return l.row.Scan(append(l.cols, dest...)...) }
