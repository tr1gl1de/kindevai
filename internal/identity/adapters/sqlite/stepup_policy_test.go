package sqlite

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KIN-440: many requests racing for one single-use grant — exactly one wins.
func TestStepUpConcurrentConsumeOfSingleUseGrant(t *testing.T) {
	t.Parallel()
	r, _, hash, now := stepUpFixture(t)
	ctx := t.Context()
	if err := r.CreateGrant(ctx, domain.NewStepUpGrant("g1", hash, "u1", "terminal:r1", domain.StepUpPasskey, now)); err != nil {
		t.Fatal(err)
	}
	const n = 16
	var wins atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Go(func() {
			ok, err := r.ConsumeGrant(ctx, hash, "terminal:r1", now.Add(time.Second))
			if err != nil {
				errs <- err
				return
			}
			if ok {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if w := wins.Load(); w != 1 {
		t.Fatalf("winners = %d, want 1", w)
	}
}

// SessionGrants returns the unexpired grants of one session (used or not), never another session's.
func TestStepUpSessionGrants(t *testing.T) {
	t.Parallel()
	r, sessions, hash, now := stepUpFixture(t)
	ctx := t.Context()
	other := domain.HashSessionToken("other")
	if err := sessions.Create(ctx, domain.Session{TokenHash: other, UserID: "u1", CreatedAt: now, LastSeenAt: now, Via: domain.ViaPassword}); err != nil {
		t.Fatal(err)
	}
	for _, g := range []domain.StepUpGrant{
		domain.NewStepUpGrant("old", hash, "u1", "autonomy:p0", domain.StepUpPasskey, now.Add(-domain.StepUpGrantTTL)),
		domain.NewStepUpGrant("mine", hash, "u1", "autonomy:p1", domain.StepUpPasskey, now),
		domain.NewStepUpGrant("theirs", other, "u1", "autonomy:p1", domain.StepUpPasskey, now),
	} {
		if err := r.CreateGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.SessionGrants(ctx, hash, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "mine" || got[0].Scope != "autonomy:p1" || got[0].Method != domain.StepUpPasskey ||
		got[0].UserID != "u1" || !got[0].ExpiresAt.Equal(now.Add(domain.StepUpGrantTTL)) || got[0].UsedAt != nil {
		t.Fatalf("SessionGrants = %+v", got)
	}
	if err := r.RevokeByUser(ctx, "u1"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.SessionGrants(ctx, hash, now.Add(time.Minute)); err != nil || len(got) != 0 {
		t.Fatalf("after RevokeByUser = %v %v, want none", got, err)
	}
}
