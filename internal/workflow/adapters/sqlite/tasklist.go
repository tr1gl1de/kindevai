package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TaskStandings implements app.Repository (KIN-627): one query over the (project_id, state) index.
func (r *Repository) TaskStandings(ctx context.Context, projectIDs []string, states []domain.TaskState) ([]app.TaskStanding, error) {
	where, args, ok := taskWhere(app.TaskFilter{ProjectIDs: projectIDs, States: states})
	if !ok {
		return nil, nil
	}
	var out []app.TaskStanding
	err := each(ctx, db.Conn(ctx, r.db), "SELECT t.id, t.state, t.block_reason, t.created_at FROM tasks t WHERE "+where,
		func(rows *sql.Rows) error {
			var t app.TaskStanding
			var reason sql.NullString
			var created string
			err := rows.Scan(&t.ID, &t.State, &reason, &created)
			if err == nil {
				t.CreatedAt, err = parseTS(created)
			}
			t.Reason = domain.WaitReason(reason.String)
			out = append(out, t)
			return err
		}, args...)
	if err != nil {
		return nil, fmt.Errorf("reading task standings: %w", err)
	}
	return out, nil
}

// TaskCounts implements app.Repository (KIN-627).
func (r *Repository) TaskCounts(ctx context.Context, projectIDs []string, states []domain.TaskState) (map[domain.TaskState]int, error) {
	out := map[domain.TaskState]int{}
	where, args, ok := taskWhere(app.TaskFilter{ProjectIDs: projectIDs, States: states})
	if !ok {
		return out, nil
	}
	err := each(ctx, db.Conn(ctx, r.db), "SELECT t.state, count(*) FROM tasks t WHERE "+where+" GROUP BY t.state",
		func(rows *sql.Rows) error {
			var st domain.TaskState
			var n int
			err := rows.Scan(&st, &n)
			out[st] = n
			return err
		}, args...)
	if err != nil {
		return nil, fmt.Errorf("counting tasks: %w", err)
	}
	return out, nil
}
