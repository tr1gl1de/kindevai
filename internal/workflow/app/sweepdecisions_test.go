package app

import (
	"context"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type unsavableDecisions struct{ DecisionRepository }

func (unsavableDecisions) SaveDecision(context.Context, domain.Decision) error {
	return errors.New("disk full")
}

// KIN-635: a request whose closing failed is still open, so the sweep does not count it as expired.
func TestSweepCountsOnlyRequestsItClosed(t *testing.T) {
	t.Parallel()
	e, _, _, _, _, _ := pressEnv(t, onlyStep(), askChoice)
	e.clock.Add(domain.DefaultDecisionTTL)
	e.svc.Decisions = unsavableDecisions{e.svc.Decisions}
	n, err := e.svc.SweepDecisions(t.Context())
	if err == nil || n != 0 {
		t.Fatalf("expired %d, %v; want 0 and the error", n, err)
	}
}
