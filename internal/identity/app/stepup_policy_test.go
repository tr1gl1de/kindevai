package app

import (
	"context"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// countingStepUpRepo serves SessionGrants from memory and counts ConsumeGrant calls.
type countingStepUpRepo struct {
	StepUpRepository
	grants   []domain.StepUpGrant
	consumes int
}

func (r *countingStepUpRepo) SessionGrants(context.Context, []byte, time.Time) ([]domain.StepUpGrant, error) {
	return r.grants, nil
}

func (r *countingStepUpRepo) ConsumeGrant(context.Context, []byte, domain.StepUpScope, time.Time) (bool, error) {
	r.consumes++
	return true, nil
}

// KIN-440: a sensitive scope is checked against the session's grants and never uses one up (no ConsumeGrant);
// a dangerous scope always goes through the atomic ConsumeGrant.
func TestStepUpSensitiveConsumeNeverUsesUpAGrant(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	sess := []byte("s")
	repo := &countingStepUpRepo{grants: []domain.StepUpGrant{
		domain.NewStepUpGrant("g1", sess, "u1", "autonomy:p1", domain.StepUpPasskey, now)}}
	s := &StepUpService{Repo: repo, Now: func() time.Time { return now.Add(time.Minute) }}
	for range 3 {
		if err := s.Consume(t.Context(), sess, "autonomy:p2"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Consume(t.Context(), sess, "approval:a1"); err == nil {
		t.Fatal("autonomy grant opened an approval")
	}
	if repo.consumes != 0 {
		t.Fatalf("ConsumeGrant called %d times for sensitive scopes", repo.consumes)
	}
	if err := s.Consume(t.Context(), sess, "terminal:r1"); err != nil || repo.consumes != 1 {
		t.Fatalf("dangerous consume = %v, ConsumeGrant calls %d", err, repo.consumes)
	}
}
