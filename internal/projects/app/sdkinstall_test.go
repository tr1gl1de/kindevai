package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// The setting is on by default and only the Owner reads or changes it; a change is audited once.
func TestSDKInstallSettingIsTheOwnersAndOnByDefault(t *testing.T) {
	t.Parallel()
	s, web, api := seeded(t) // alice: admin of web, bob: member of api
	if m, err := s.SDKInstall(t.Context(), owner, web.ID); err != nil || !m.Allowed() || m.Decided {
		t.Fatalf("default: %+v %v", m, err)
	}
	if ok, err := s.SDKInstallAllowed(t.Context(), web.ID); err != nil || !ok {
		t.Fatalf("the scheduler's default: %v %v", ok, err)
	}
	for _, c := range []struct {
		who     domain.Actor
		project string
		want    error
	}{{alice, web.ID, domain.ErrForbidden}, {bob, api.ID, domain.ErrForbidden}, {bob, web.ID, domain.ErrNotFound},
		{owner, "gone", domain.ErrNotFound}} {
		if _, err := s.SDKInstall(t.Context(), c.who, c.project); !errors.Is(err, c.want) {
			t.Errorf("%s reads %s: %v, want %v", c.who.UserID, c.project, err, c.want)
		}
		if _, err := s.SetSDKInstall(t.Context(), c.who, c.project, false); !errors.Is(err, c.want) {
			t.Errorf("%s changes %s: %v, want %v", c.who.UserID, c.project, err, c.want)
		}
	}
	if ok, _ := s.SDKInstallAllowed(t.Context(), web.ID); !ok {
		t.Fatal("a refused change turned the install off")
	}
	kinds := func() []string {
		var out []string
		for _, e := range s.Audit.(*memAudit).entries {
			if e.Kind == KindSDKInstallOn || e.Kind == KindSDKInstallOff {
				out = append(out, e.Kind+" "+e.ProjectID)
			}
		}
		return out
	}
	if _, err := s.SetSDKInstall(t.Context(), owner, web.ID, true); err != nil || len(kinds()) != 0 {
		t.Fatalf("setting the default again: %v, audited %v", err, kinds())
	}
	m, err := s.SetSDKInstall(t.Context(), owner, web.ID, false)
	if err != nil || m.Allowed() || !m.Decided || m.By != owner.Login {
		t.Fatalf("off: %+v %v", m, err)
	}
	if ok, _ := s.SDKInstallAllowed(t.Context(), web.ID); ok {
		t.Fatal("off is not what the scheduler reads")
	}
	if ok, _ := s.SDKInstallAllowed(t.Context(), api.ID); !ok {
		t.Fatal("off in one project turned it off in another")
	}
	if _, err := s.SetSDKInstall(t.Context(), owner, web.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSDKInstall(t.Context(), owner, web.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := kinds(); len(got) != 2 || got[0] != KindSDKInstallOff+" "+web.ID || got[1] != KindSDKInstallOn+" "+web.ID {
		t.Fatalf("audited %v", got)
	}
}
