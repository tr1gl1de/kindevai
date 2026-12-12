package main

import (
	"context"
	"errors"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// autonomyFacts tells the approvals context what makes unattended work in a project risky (KIN-291): repositories
// anyone can open issues in, and a tracker whose users the platform does not know.
type autonomyFacts struct {
	repos   *integrationsapp.Service
	tracker *trackerdb.Repository
}

var _ approvalsapp.ProjectFacts = autonomyFacts{}

func (f autonomyFacts) Repositories(ctx context.Context, projectID string) ([]approvalsapp.RepositoryFact, error) {
	rs, err := f.repos.RepositoriesOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]approvalsapp.RepositoryFact, 0, len(rs))
	for _, r := range rs {
		out = append(out, approvalsapp.RepositoryFact{Name: r.FullName(), Public: r.GitHub.Public})
	}
	return out, nil
}

// ExternalTracker: a project without tracker settings uses YouTrack (KIN-241).
func (f autonomyFacts) ExternalTracker(ctx context.Context, projectID string) (bool, error) {
	st, err := f.tracker.Settings(ctx, projectID)
	if errors.Is(err, tracker.ErrNotFound) {
		return true, nil
	}
	return st.Provider != tracker.ProviderLocal, err
}
