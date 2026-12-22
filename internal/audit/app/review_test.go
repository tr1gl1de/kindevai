package app

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// kindRepo is a memRepo whose Query also honours Kind (exact), From and Before, as the review needs.
type kindRepo struct{ memRepo }

func (k *kindRepo) Query(_ context.Context, f domain.Filter) ([]domain.Event, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []domain.Event
	for i := len(k.events) - 1; i >= 0 && len(out) < f.Limit; i-- {
		e := k.events[i]
		if (f.Kind == "" || string(e.Kind) == f.Kind) && !e.At.Before(f.From) && (f.Before == 0 || e.ID < f.Before) {
			out = append(out, e)
		}
	}
	return out, nil
}

// fakeTarget is one context's objects: id → state; Revoke makes an active object inactive.
type fakeTarget struct {
	mu      sync.Mutex
	state   map[string]domain.ReviewState
	revoked []string
	fail    error
}

func (f *fakeTarget) ReviewState(_ context.Context, _ auth.Principal, id string) (domain.ReviewState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if st, ok := f.state[id]; ok {
		return st, nil
	}
	return domain.ReviewInactive, nil
}

func (f *fakeTarget) Revoke(_ context.Context, _ auth.Principal, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.revoked = append(f.revoked, id)
	f.state[id] = domain.ReviewInactive
	return nil
}

func newReview(t *testing.T) (*ReviewService, *kindRepo, map[domain.ReviewType]*fakeTarget) {
	t.Helper()
	repo := &kindRepo{}
	clock := now.Add(-48 * time.Hour)
	audit := &Service{Repo: repo, Now: func() time.Time { return clock }}
	rec := func(actor Actor, kind, subject string, d map[string]string) {
		clock = clock.Add(time.Hour)
		if err := audit.Record(t.Context(), Entry{Actor: actor, Kind: kind, Subject: subject, Details: d}); err != nil {
			t.Fatal(err)
		}
	}
	rec(UserActor(owner), "user.created", "user:u-old", map[string]string{"login": "old"}) // before the window
	rec(UserActor(owner), "user.created", "user:u-mal", map[string]string{"login": "mallory"})
	rec(UserActor(owner), "invitation.created", "invitation:i1", map[string]string{"role": "member"})
	rec(UserActor(owner), "runner.token_created", "runner_enrollment:t1", nil)
	rec(UserActor(owner), "user.password_reset", "user:u-bob", map[string]string{"login": "bob"})
	rec(UserActor(owner), "integration.youtrack_change_requested", "integration:youtrack", map[string]string{"baseUrl": "https://new.example"}) // KIN-589
	rec(UserActor(owner), "integration.github_change_requested", "integration:github", map[string]string{"appId": "43"})                        // KIN-613
	rec(UserActor(owner), "artifact.share_created", "task:k1", map[string]string{"share": "s1", "name": "a.md"})
	targets := map[domain.ReviewType]*fakeTarget{
		domain.ReviewAccount:         {state: map[string]domain.ReviewState{"u-old": domain.ReviewActive, "u-mal": domain.ReviewActive, "u-own": domain.ReviewProtected}},
		domain.ReviewInvitation:      {state: map[string]domain.ReviewState{"i1": domain.ReviewActive}},
		domain.ReviewEnrollmentToken: {state: map[string]domain.ReviewState{"t1": domain.ReviewInactive}},
	}
	svc := &ReviewService{Audit: audit, Targets: map[domain.ReviewType]ReviewTarget{}, Now: func() time.Time { return now }}
	for k, v := range targets {
		svc.Targets[k] = v
	}
	return svc, repo, targets
}

func TestReviewListsWhatWasCreatedInTheWindow(t *testing.T) {
	t.Parallel()
	svc, _, _ := newReview(t)
	since := now.Add(-48*time.Hour + 90*time.Minute) // after u-old (+1h), before mallory (+2h)
	r, err := svc.Review(t.Context(), owner, since)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		ref   domain.ReviewRef
		state domain.ReviewState
	}
	want := []row{
		{domain.ReviewRef{Type: domain.ReviewAccount, ID: "u-mal"}, domain.ReviewActive},
		{domain.ReviewRef{Type: domain.ReviewInvitation, ID: "i1"}, domain.ReviewActive},
		{domain.ReviewRef{Type: domain.ReviewEnrollmentToken, ID: "t1"}, domain.ReviewInactive},
		{domain.ReviewRef{Type: domain.ReviewShareLink, ID: "s1"}, domain.ReviewInactive}, // share links off: no target
	}
	if len(r.Items) != len(want) {
		t.Fatalf("items = %+v", r.Items)
	}
	for i, w := range want {
		if r.Items[i].ReviewRef != w.ref || r.Items[i].State != w.state || r.Items[i].Creator.Label != "owner" {
			t.Errorf("item %d = %+v, want %+v", i, r.Items[i], w)
		}
	}
	if len(r.Changes) != 3 || r.Changes[0].Kind != "user.password_reset" || r.Changes[1].Kind != "integration.youtrack_change_requested" ||
		r.Changes[2].Kind != "integration.github_change_requested" || r.Changes[1].Actor.Label != "owner" || r.Changes[2].Actor.Label != "owner" {
		t.Errorf("changes = %+v", r.Changes)
	}
	if !r.Since.Equal(since) || r.Truncated {
		t.Errorf("since %v truncated %v", r.Since, r.Truncated)
	}
}

func TestReviewDefaultsToSevenDaysAndRefusesOthers(t *testing.T) {
	t.Parallel()
	svc, _, _ := newReview(t)
	r, err := svc.Review(t.Context(), owner, time.Time{})
	if err != nil || !r.Since.Equal(now.Add(-domain.DefaultReviewWindow)) || len(r.Items) != 5 {
		t.Fatalf("default review = %+v, %v", r, err)
	}
	if _, err := svc.Review(t.Context(), bob, time.Time{}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("non-Owner review: %v", err)
	}
	if _, err := svc.Review(t.Context(), owner, now.Add(time.Hour)); !errors.Is(err, domain.ErrInvalidReview) {
		t.Errorf("future window: %v", err)
	}
	if _, err := svc.Revoke(t.Context(), bob, []domain.ReviewRef{{Type: domain.ReviewAccount, ID: "u-mal"}}); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("non-Owner revoke: %v", err)
	}
}

func TestReviewRevokesThroughTheOwningContext(t *testing.T) {
	t.Parallel()
	svc, repo, targets := newReview(t)
	refs := []domain.ReviewRef{
		{Type: domain.ReviewAccount, ID: "u-mal"},
		{Type: domain.ReviewInvitation, ID: "i1"},
		{Type: domain.ReviewEnrollmentToken, ID: "t1"}, // already used
		{Type: domain.ReviewAccount, ID: "u-own"},      // an Owner
		{Type: domain.ReviewShareLink, ID: "s1"},       // context off
	}
	res, err := svc.Revoke(t.Context(), owner, refs)
	if err != nil {
		t.Fatal(err)
	}
	want := []RevokeStatus{RevokeDone, RevokeDone, RevokeAlready, RevokeSkipped, RevokeAlready}
	for i, w := range want {
		if res[i].ReviewRef != refs[i] || res[i].Status != w {
			t.Errorf("result %d = %+v, want %s", i, res[i], w)
		}
	}
	if got := targets[domain.ReviewAccount].revoked; len(got) != 1 || got[0] != "u-mal" {
		t.Errorf("accounts revoked = %v", got)
	}
	last := repo.events[len(repo.events)-1]
	if last.Kind != KindReviewRevoked || last.Details["revoked"] != "2" || last.Details["items"] != "5" || last.Actor.ID != owner.UserID {
		t.Errorf("bulk audit = %+v", last)
	}
	// Revoking again changes nothing and the single-item path records no bulk event.
	n := len(repo.events)
	res, err = svc.Revoke(t.Context(), owner, refs[:1])
	if err != nil || res[0].Status != RevokeAlready || len(repo.events) != n {
		t.Errorf("second revoke = %+v, %v, events %d→%d", res, err, n, len(repo.events))
	}
}

func TestReviewRevokeKeepsGoingAfterAFailure(t *testing.T) {
	t.Parallel()
	svc, _, targets := newReview(t)
	targets[domain.ReviewAccount].fail = errors.New("database is locked")
	res, err := svc.Revoke(t.Context(), owner, []domain.ReviewRef{{Type: domain.ReviewAccount, ID: "u-mal"},
		{Type: domain.ReviewInvitation, ID: "i1"}})
	if err != nil || res[0].Status != RevokeFailed || res[1].Status != RevokeDone {
		t.Fatalf("results = %+v, %v", res, err)
	}
	if _, err := svc.Revoke(t.Context(), owner, nil); !errors.Is(err, domain.ErrInvalidReview) {
		t.Errorf("empty revoke: %v", err)
	}
}

func TestReviewPagesThroughTheWindowUpToTheCap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		n         int
		truncated bool
	}{{reviewEventCap, false}, {reviewEventCap + 1, true}} {
		repo := &kindRepo{}
		audit := &Service{Repo: repo, Now: func() time.Time { return now.Add(-time.Hour) }}
		for i := range c.n {
			if err := audit.Record(t.Context(), Entry{Actor: UserActor(owner), Kind: "invitation.created",
				Subject: "invitation:i" + strconv.Itoa(i)}); err != nil {
				t.Fatal(err)
			}
		}
		svc := &ReviewService{Audit: audit, Now: func() time.Time { return now }}
		r, err := svc.Review(t.Context(), owner, time.Time{})
		if err != nil || len(r.Items) != reviewEventCap || r.Truncated != c.truncated {
			t.Errorf("%d events: %d items, truncated %v, %v", c.n, len(r.Items), r.Truncated, err)
		}
	}
}
