package sqlite

import (
	"context"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AskedReportsEnded returns the reports with a request key that were done or failed since then, the newest limit of them
// (KIN-704).
func (r *Repository) AskedReportsEnded(ctx context.Context, since time.Time, limit int) ([]domain.Report, error) {
	return r.reports(ctx, `state IN ('done', 'failed') AND request_key IS NOT NULL AND ended_at >= ? ORDER BY ended_at DESC, id LIMIT ?`,
		ts(since), limit)
}
