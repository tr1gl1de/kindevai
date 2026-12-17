package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// AC (KIN-482): taking the agent's recommended option follows the Owner's switch for every repository the step works
// on or reads (the strictest decides); a pause, the task's "ask me" or a member's task the Owner decides keep the
// question with the Owner.
func TestAutoDecideFollowsTheSwitchPauseAskMeAndMembers(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	may := func(repos ...string) bool {
		t.Helper()
		by, err := e.svc.MayTakeRecommended(t.Context(), "t1", repos)
		if err != nil {
			t.Fatal(err)
		}
		return by != nil
	}
	if may("api") || may() {
		t.Fatal("taken without a setting")
	}
	if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", AutonomyInput{Project: domain.Autonomy{AutoDecide: true},
		Repositories: map[string]domain.Autonomy{"web": {}}}); err != nil {
		t.Fatal(err)
	}
	by, err := e.svc.MayTakeRecommended(t.Context(), "t1", []string{"api"})
	if err != nil || by == nil || by.By != owner.Login {
		t.Fatalf("allowed by %+v %v", by, err)
	}
	if may("api", "web") || may("web") {
		t.Fatal("a repository that does not allow it")
	}
	e.store.pauses["p1"] = &domain.Hold{}
	if may("api") {
		t.Error("paused")
	}
	e.store.pauses["p1"], e.store.asks["t1"] = nil, &domain.Hold{}
	if may("api") {
		t.Error("ask me")
	}
	e.store.asks["t1"], e.store.members["t1"] = nil, domain.Hold{ByID: member.UserID, By: member.Login}
	if may("api") {
		t.Error("a member's task without the Owner's permit")
	}
}

// AC (KIN-482): switching it on is the Owner's loosening (warnings confirmed), audited old → new; off tightens freely.
func TestAutoDecideIsTheOwnersAuditedLoosening(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	public := true
	e.facts.repos = []RepositoryFact{{Name: "api", Public: &public}}
	on := AutonomyInput{Project: domain.Autonomy{AutoDecide: true}}
	var ex *ExposureError
	if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", on); !errors.As(err, &ex) {
		t.Fatalf("unconfirmed: %v", err)
	}
	for _, p := range []auth.Principal{admin, member} {
		if _, err := e.svc.SetAutonomy(t.Context(), p, "p1", on); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s: %v", p.Login, err)
		}
	}
	on.Acknowledged = []domain.Exposure{domain.ExposurePublicRepository}
	if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", on); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", AutonomyInput{}); err != nil {
		t.Fatalf("switching it off: %v", err)
	}
	var got []string
	for _, a := range e.audit.entries {
		if a.Kind == KindAutonomyUpdated {
			got = append(got, a.Details["project"])
		}
	}
	if want := []string{"ask → agent's recommended option on decisions", "agent's recommended option on decisions → ask"}; len(got) != 2 ||
		got[0] != want[0] || got[1] != want[1] {
		t.Errorf("audit %q", got)
	}
}

// AC (KIN-482): a taken recommendation is journalled with the setting that allowed it (shown on the task) and audited.
func TestATakenRecommendationIsJournalledAndAudited(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	e.set(t, domain.Autonomy{AutoDecide: true})
	by, err := e.svc.MayTakeRecommended(t.Context(), "t1", []string{"api"})
	if err != nil || by == nil {
		t.Fatal(by, err)
	}
	e.submit(t, 2, snapshot(domain.RiskL2, "docs")) // KIN-482 review: a newer revision is not the one the run executes
	if err := e.svc.RecommendedTaken(t.Context(), "t1", "api", "dec-1", "sqlite", 1, domain.RiskL1, *by); err != nil {
		t.Fatal(err)
	}
	v, err := e.svc.TaskAutonomy(t.Context(), owner, "t1")
	if err != nil || len(v.Actions) != 1 {
		t.Fatalf("%+v %v", v.Actions, err)
	}
	if a := v.Actions[0]; a.Action != domain.AutoDecision || a.Repository != "api" || a.Head != "dec-1" || a.EnabledBy != owner.Login ||
		a.Revision != 1 || a.ProjectID != "p1" {
		t.Fatalf("journal %+v", a)
	}
	a := e.audit.entries[len(e.audit.entries)-1]
	if a.Kind != KindAutonomyDecided || a.Details["decision"] != "dec-1" || a.Details["option"] != "sqlite" ||
		a.Details["enabledBy"] != owner.Login || a.Subject != "task:t1" || a.Details["planRevision"] != "1" || a.Details["risk"] != "L1" {
		t.Fatalf("audit %+v", a)
	}
}
