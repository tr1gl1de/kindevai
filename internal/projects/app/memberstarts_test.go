package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// before makes the project one from before the setting existed (KIN-384).
func before(s *Service, projectID string) { delete(s.Repo.(*memRepo).starts, projectID) }

func TestMembersOfANewProjectStartAgents(t *testing.T) {
	t.Parallel()
	s, web, api := seeded(t) // alice: admin of web, bob: member of api
	for _, c := range []struct {
		project, user string
		want          bool
	}{{api.ID, "u-bob", true}, {web.ID, "u-alice", true}, {web.ID, "u-owner", true}, {web.ID, "u-bob", false}, {"gone", "u-bob", false}} {
		if got, err := s.Starter(t.Context(), c.project, c.user); err != nil || got.MayStart != c.want {
			t.Errorf("%s in %s: %v %v", c.user, c.project, got, err)
		}
	}
	if err := s.RemoveMember(t.Context(), owner, api.ID, "bob"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Starter(t.Context(), api.ID, "u-bob"); got.MayStart || got.Manager {
		t.Fatal("a removed member may still start agents")
	}
	if got, _ := s.Starter(t.Context(), web.ID, "u-alice"); !got.Manager || got.Login != "alice" {
		t.Fatalf("admin %+v", got)
	}
	if got, _ := s.Starter(t.Context(), web.ID, ""); got != (Starter{}) {
		t.Fatalf("nobody %+v", got)
	}
}

func TestAnExistingProjectKeepsItsRightsUntilTheOwnerDecides(t *testing.T) {
	t.Parallel()
	s, web, api := seeded(t)
	before(s, api.ID)
	before(s, web.ID) // has no plain member: nothing to tell
	can := func() (start, tag bool) {
		st, _ := s.Starter(t.Context(), api.ID, "u-bob")
		tag, _ = s.CanStartByTag(t.Context(), api.ID, "u-bob")
		return st.MayStart, tag
	}
	if start, tag := can(); start || !tag {
		t.Fatalf("undecided: start %v tag %v", start, tag)
	}
	ps, err := s.MemberStartsNotice(t.Context(), owner)
	if err != nil || len(ps) != 1 || ps[0].ID != api.ID {
		t.Fatalf("notice %v %v", ps, err)
	}
	if ps, _ := s.MemberStartsNotice(t.Context(), bob); ps != nil {
		t.Fatalf("a member got the Owner's notice: %v", ps)
	}
	if err := s.DismissMemberStartsNotice(t.Context(), owner, []string{api.ID}); err != nil {
		t.Fatal(err)
	}
	if ps, _ := s.MemberStartsNotice(t.Context(), owner); len(ps) != 0 {
		t.Fatalf("dismissed, still shown: %v", ps)
	}
	if start, tag := can(); start || !tag {
		t.Fatalf("closing the notice changed rights: start %v tag %v", start, tag)
	}
	if err := s.SetMemberStarts(t.Context(), owner, []string{api.ID, api.ID}, true); err != nil {
		t.Fatal(err)
	}
	if start, _ := can(); !start {
		t.Fatal("allowed, still refused")
	}
	if err := s.SetMemberStarts(t.Context(), owner, []string{api.ID}, false); err != nil {
		t.Fatal(err)
	}
	if start, tag := can(); start || tag {
		t.Fatalf("refused: start %v tag %v", start, tag)
	}
	if err := s.SetMemberStarts(t.Context(), owner, []string{api.ID}, false); err != nil { // no change, no record
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range s.Audit.(*memAudit).entries {
		if e.ProjectID == api.ID && e.Subject == "project:"+api.ID && e.Kind != KindProjectCreated {
			kinds = append(kinds, e.Kind)
			if e.Actor.ID != "u-owner" {
				t.Errorf("%s names %q", e.Kind, e.Actor.ID)
			}
		}
	}
	if len(kinds) != 3 || kinds[0] != KindMemberStartsNoticeDismissed || kinds[1] != KindMemberStartsOn || kinds[2] != KindMemberStartsOff {
		t.Fatalf("audit %v", kinds)
	}
}

func TestOnlyTheOwnerDecides(t *testing.T) {
	t.Parallel()
	s, web, api := seeded(t)
	for _, c := range []struct {
		name    string
		actor   domain.Actor
		project string
		want    error
	}{{"admin", alice, web.ID, domain.ErrForbidden}, {"member", bob, api.ID, domain.ErrForbidden},
		{"another project's member", bob, web.ID, domain.ErrNotFound}, {"unknown project", owner, "gone", domain.ErrNotFound}} {
		if err := s.SetMemberStarts(t.Context(), c.actor, []string{c.project}, true); !errors.Is(err, c.want) {
			t.Errorf("%s sets: %v", c.name, err)
		}
		if err := s.DismissMemberStartsNotice(t.Context(), c.actor, []string{c.project}); !errors.Is(err, c.want) {
			t.Errorf("%s dismisses: %v", c.name, err)
		}
	}
	if _, err := s.MemberStarts(t.Context(), alice, web.ID); err != nil {
		t.Errorf("the project's admin reads it: %v", err)
	}
	if _, err := s.MemberStarts(t.Context(), bob, api.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("a member reads it: %v", err)
	}
	var ve *domain.ValidationError
	if err := s.SetMemberStarts(t.Context(), owner, nil, true); !errors.As(err, &ve) {
		t.Errorf("no projects: %v", err)
	}
}
