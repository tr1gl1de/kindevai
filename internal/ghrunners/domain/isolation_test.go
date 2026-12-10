package domain

import (
	"errors"
	"testing"
	"time"
)

func intp(n int) *int { return &n }

// AC (KIN-217): host-socket is refused on nodes hosting third-party applications unless confirmed, never for a
// public repository; an unknown or stale container count fails closed.
func TestCheckHostSocket(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	fresh, stale := now.Add(-time.Minute), now.Add(-ForeignFresh-time.Second)
	private, public := Repository{ID: 1, FullName: "a/b", Private: true}, Repository{ID: 2, FullName: "a/c"}
	node := func(critical bool, foreign *int, at *time.Time) Node {
		return Node{ID: "n", CriticalApps: critical, ForeignContainers: foreign, ForeignAt: at}
	}
	cases := []struct {
		name      string
		repo      Repository
		node      Node
		confirmed bool
		want      error
	}{
		{"clean node", private, node(false, intp(0), &fresh), false, nil},
		{"foreign containers", private, node(false, intp(3), &fresh), false, ErrCriticalApps},
		{"foreign containers confirmed", private, node(false, intp(3), &fresh), true, nil},
		{"flagged node", private, node(true, intp(0), &fresh), false, ErrCriticalApps},
		{"flagged node confirmed", private, node(true, intp(0), &fresh), true, nil},
		{"unknown count fails closed", private, node(false, nil, &fresh), false, ErrCriticalApps},
		{"never reported", private, node(false, nil, nil), false, ErrCriticalApps},
		{"stale count fails closed", private, node(false, intp(0), &stale), false, ErrCriticalApps},
		{"public repository", public, node(false, intp(0), &fresh), true, ErrPublicRepository},
	}
	for _, c := range cases {
		err := CheckHostSocket(c.repo, c.node.HostProtected(now), c.confirmed)
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestModeProfiles(t *testing.T) {
	t.Parallel()
	ps := ModeProfiles([]string{ModeDind, ModeIsolated}, true)
	if len(ps) != 3 {
		t.Fatalf("%d profiles", len(ps))
	}
	byMode := map[string]ModeProfile{}
	for _, p := range ps {
		byMode[p.Mode] = p
	}
	if d := byMode[ModeDind]; !d.Available || !d.Recommended || !d.ResourceGuarantee || d.SecurityBoundary || d.Trusted {
		t.Errorf("dind %+v", d)
	}
	if i := byMode[ModeIsolated]; !i.ResourceGuarantee || !i.SecurityBoundary || i.Recommended {
		t.Errorf("isolated %+v", i)
	}
	h := byMode[ModeHostSocket]
	if h.Available || h.ResourceGuarantee || h.SecurityBoundary || !h.Trusted || !h.NeedsConfirmation ||
		h.Risk != RiskHostSocketRoot {
		t.Errorf("host-socket %+v", h)
	}
	if ModeProfiles(nil, false)[2].NeedsConfirmation {
		t.Error("an unprotected node needs no confirmation")
	}
}
