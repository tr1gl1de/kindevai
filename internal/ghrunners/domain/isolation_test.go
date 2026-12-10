package domain

import (
	"errors"
	"testing"
)

func intp(n int) *int { return &n }

// AC (KIN-217): host-socket is refused on nodes hosting third-party applications unless confirmed, never for a
// public repository; an unknown container count fails closed.
func TestCheckHostSocket(t *testing.T) {
	t.Parallel()
	private, public := Repository{ID: 1, FullName: "a/b", Private: true}, Repository{ID: 2, FullName: "a/c"}
	cases := []struct {
		name      string
		repo      Repository
		critical  bool
		foreign   *int
		confirmed bool
		want      error
	}{
		{"clean node", private, false, intp(0), false, nil},
		{"foreign containers", private, false, intp(3), false, ErrCriticalApps},
		{"foreign containers confirmed", private, false, intp(3), true, nil},
		{"flagged node", private, true, intp(0), false, ErrCriticalApps},
		{"flagged node confirmed", private, true, intp(0), true, nil},
		{"unknown count fails closed", private, false, nil, false, ErrCriticalApps},
		{"public repository", public, false, intp(0), true, ErrPublicRepository},
	}
	for _, c := range cases {
		err := CheckHostSocket(c.repo, HostProtected(c.critical, c.foreign), c.confirmed)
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
