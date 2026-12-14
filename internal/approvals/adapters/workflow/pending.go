package workflow

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	wfapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// Pending gives the workflow's blockers read model (KIN-244) the approvals the Owner has not decided.
type Pending struct{ Svc *app.Service }

var _ wfapp.PendingApprovals = Pending{}

// PendingApprovals implements wfapp.PendingApprovals.
func (p Pending) PendingApprovals(ctx context.Context, projectIDs []string) ([]wfapp.PendingApproval, error) {
	as, err := p.Svc.PendingIn(ctx, projectIDs)
	if err != nil {
		return nil, translate(err)
	}
	out := make([]wfapp.PendingApproval, 0, len(as))
	for _, a := range as {
		out = append(out, wfapp.PendingApproval{ID: a.ID, TaskID: a.TaskID, Revision: a.Revision,
			Merge: a.Scope == domain.ScopeIntegrateDev, StepID: a.StepID, RequestedAt: a.RequestedAt})
	}
	return out, nil
}
