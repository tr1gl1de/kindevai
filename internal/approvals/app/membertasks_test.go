package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

const ivan = "u-ivan"

// memberEnv is a project whose task a member started.
func memberEnv(t *testing.T, a domain.Autonomy, permit bool) (autoEnv, starters) {
	t.Helper()
	e := newAutoEnv()
	who := starters{"u-owner": {Login: "owner", Manager: true, MayStart: true}, "u-admin": {Login: "anna", Manager: true, MayStart: true},
		ivan: {Login: "ivan", MayStart: true}}
	e.svc.Starters = who
	if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", AutonomyInput{Project: a, MemberTasks: &permit}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.TaskStarted(t.Context(), "p1", "t1", ivan); err != nil {
		t.Fatal(err)
	}
	return e, who
}

// KIN-384: the trap. Whatever the project's autonomy and the plan's risk, a member's task asks the Owner twice, unless the
// Owner gave the permit; then it behaves like everybody's.
func TestAMembersTaskAsksTheOwnerUnlessPermitted(t *testing.T) {
	t.Parallel()
	all := domain.Autonomy{Start: true, Merge: true, ReleasePR: true}
	both := []domain.Scope{domain.ScopeExecute, domain.ScopeIntegrateDev}
	for _, c := range []struct {
		name   string
		set    domain.Autonomy
		permit bool
		risk   domain.Risk
		start  StartDecision
		merge  MergeBasis
		asked  []domain.Scope
	}{
		{"ask L0", domain.Autonomy{}, false, domain.RiskL0, StartNeedsApproval, "", both},
		{"ask L1", domain.Autonomy{}, false, domain.RiskL1, StartNeedsApproval, "", both},
		{"ask L3", domain.Autonomy{}, false, domain.RiskL3, StartNeedsApproval, "", both},
		{"full L1", all, false, domain.RiskL1, StartNeedsApproval, "", both},
		{"full L3", all, false, domain.RiskL3, StartNeedsApproval, "", both},
		{"permit, ask L1", domain.Autonomy{}, true, domain.RiskL1, StartAllowed, "", []domain.Scope{domain.ScopeIntegrateDev}},
		{"permit, dev L1", dev, true, domain.RiskL1, StartAllowed, MergeByAutonomy, nil},
		{"permit, ask L2", domain.Autonomy{}, true, domain.RiskL2, StartAllowed, "", []domain.Scope{domain.ScopeIntegrateDev}},
		{"permit, full L3", all, true, domain.RiskL3, StartAllowed, "", []domain.Scope{domain.ScopeIntegrateDev}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, _ := memberEnv(t, c.set, c.permit)
			e.submit(t, 1, snapshot(c.risk, "docs"))
			var asked []domain.Scope
			for _, a := range e.pending(t) {
				asked = append(asked, a.Scope)
			}
			if slices.Sort(asked); !slices.Equal(asked, c.asked) {
				t.Errorf("asked %v, want %v", asked, c.asked)
			}
			if got := e.start(t); got != c.start {
				t.Errorf("start %s, want %s", got, c.start)
			}
			if g := e.merge(t); g.Basis != c.merge || g.Basis != "" && g.Setting.By != "owner" {
				t.Errorf("merge %+v, want %q", g, c.merge)
			}
			_, ci, _ := e.svc.MayMergeWithoutCI(t.Context(), "t1", "api")
			_, pr, _ := e.svc.MayOpenReleasePR(t.Context(), "t1", "api")
			// KIN-436: without CI by default, unless the task asks the Owner (a member's task without the permit).
			if want := c.permit && c.set == all; ci != c.permit || pr != want {
				t.Errorf("without CI %v, PR into main %v, want %v / %v", ci, pr, c.permit, want)
			}
			if done, _ := e.svc.AutoActions(t.Context(), "t1"); (len(done) > 0) != (c.start == StartAllowed) {
				t.Errorf("an unasked start must be recorded: %v", done)
			}
		})
	}
}

// The permit is read when each step happens, and only while the member may still start agents.
func TestThePermitEndsWithTheMembersRight(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, autoEnv, starters){
		"removed from the project, or disabled": func(_ *testing.T, _ autoEnv, s starters) { s[ivan] = StarterRef{Login: "ivan"} },
		"the account is gone":                   func(_ *testing.T, _ autoEnv, s starters) { delete(s, ivan) },
		"the Owner withdraws it": func(t *testing.T, e autoEnv, _ starters) {
			no := false
			if _, err := e.svc.SetAutonomy(t.Context(), owner, "p1", AutonomyInput{Project: dev, MemberTasks: &no}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, who := memberEnv(t, dev, true)
			e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
			if n := len(e.pending(t)); n != 0 {
				t.Fatalf("%d questions under the permit", n)
			}
			end(t, e, who)
			if got := e.start(t); got != StartNeedsApproval {
				t.Errorf("start %s", got)
			}
			if g := e.merge(t); g.Basis != "" {
				t.Errorf("merge %+v", g)
			}
		})
	}
}

// Managers' tasks stay as they were; a member's mark outlives a later start by an admin, who works on the member's text.
func TestWhoCountsAsAMember(t *testing.T) {
	t.Parallel()
	e, _ := memberEnv(t, dev, false)
	for _, id := range []string{"u-admin", "u-owner"} {
		if err := e.svc.TaskStarted(t.Context(), "p1", "t2", id); err != nil || len(e.store.members) != 1 {
			t.Fatalf("%s counts as a member: %v %v", id, e.store.members, err)
		}
		if err := e.svc.TaskStarted(t.Context(), "p1", "t1", id); err != nil || e.store.members["t1"].ByID != ivan {
			t.Fatalf("%s took the member's mark off: %v", id, err)
		}
	}
	for _, id := range []string{"", "u-ghost"} { // nobody known: the Owner is asked
		if err := e.svc.TaskStarted(t.Context(), "p1", "t3", id); err != nil || len(e.store.members) != 2 {
			t.Fatalf("%q: %v %v", id, e.store.members, err)
		}
	}
	e.svc.Starters = nil
	if err := e.svc.TaskStarted(t.Context(), "p1", "t1", ivan); !errors.Is(err, errNoStarters) {
		t.Fatalf("not wired: %v", err)
	}
}

// An approval covers the revision the Owner saw: what a member changes later is asked about again.
func TestAnApprovalNeverCoversALaterChange(t *testing.T) {
	t.Parallel()
	e, _ := memberEnv(t, dev, false)
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	e.wf.tasks["t1"].State = TaskAwaitingApproval // where the workflow puts a plan that waits for the Owner
	ex := find(t, e.pending(t), domain.ScopeExecute)
	for who, p := range map[string]auth.Principal{"the member": {UserID: ivan, Login: "ivan"}, "an admin": admin} {
		if _, err := e.svc.Decide(t.Context(), p, ex.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s approved: %v", who, err)
		}
	}
	if _, err := e.svc.Decide(t.Context(), owner, ex.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}); err != nil {
		t.Fatal(err)
	}
	if got := e.start(t); got != StartAllowed {
		t.Fatalf("approved: %s", got)
	}
	e.submit(t, 2, snapshot(domain.RiskL1, "docs")) // the same plan again (a retry): still a new question
	if got := e.start(t); got != StartNeedsApproval {
		t.Fatalf("revision 2: %s", got)
	}
}

func TestThePermitIsTheOwnersAuditedSetting(t *testing.T) {
	t.Parallel()
	e, _ := memberEnv(t, dev, false)
	yes := true
	in := AutonomyInput{Project: dev, MemberTasks: &yes}
	e.facts.external = true // loosening: the warnings must be confirmed
	var ex *ExposureError
	if err := e.svc.CheckAutonomy(t.Context(), owner, "p1", in); !errors.As(err, &ex) {
		t.Fatalf("no warning: %v", err)
	}
	in.Acknowledged = ex.Missing
	if _, err := e.svc.SetAutonomy(t.Context(), admin, "p1", in); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("an admin set it: %v", err)
	}
	v, err := e.svc.SetAutonomy(t.Context(), owner, "p1", in)
	if err != nil || v.MemberPermit == nil || v.MemberPermit.By != "owner" {
		t.Fatalf("%+v %v", v.MemberPermit, err)
	}
	if v, err = e.svc.SetAutonomy(t.Context(), owner, "p1", AutonomyInput{Project: dev}); err != nil || v.MemberPermit == nil {
		t.Fatalf("a request without it changed it: %v", err)
	}
	i := slices.Index(e.audit.kinds(), KindAutonomyUpdated)
	for j, k := range e.audit.kinds() {
		if k == KindAutonomyUpdated {
			i = j
		}
	}
	last := e.audit.entries[i]
	if last.Details["memberTasks"] != "ask → as everybody's" || last.Details["project"] != "" {
		t.Fatalf("audit %v", last.Details)
	}
}

func TestTheTaskAndTheApprovalNameTheMember(t *testing.T) {
	t.Parallel()
	e, _ := memberEnv(t, dev, false)
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	v, err := e.svc.TaskAutonomy(t.Context(), owner, "t1")
	if err != nil || v.Member == nil || v.Member.By != "ivan" || !v.MemberHeld {
		t.Fatalf("task %+v %v", v, err)
	}
	l, err := e.svc.List(t.Context(), owner, ListQuery{})
	if err != nil || len(l) == 0 || l[0].Member != "ivan" {
		t.Fatalf("list %+v %v", l, err)
	}
	d, err := e.svc.Get(t.Context(), owner, l[0].ID)
	if err != nil || d.Member != "ivan" {
		t.Fatalf("detail %q %v", d.Member, err)
	}
}
