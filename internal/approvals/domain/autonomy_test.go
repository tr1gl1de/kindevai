package domain

import (
	"testing"
	"time"
)

func TestAutonomyPresets(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a    Autonomy
		want Preset
	}{
		{Autonomy{}, PresetAsk},
		{Autonomy{Start: true, Merge: true}, PresetDev},
		{Autonomy{Start: true, Merge: true, RequireCI: true}, PresetDev}, // a fact about the repository, not a level
		{Autonomy{Start: true, Merge: true, ReleasePR: true}, PresetMain},
		{Autonomy{ReleasePR: true}, PresetCustom},
		{Autonomy{Start: true}, PresetCustom},
		{Autonomy{Merge: true}, PresetCustom},
		{Autonomy{RequireCI: true}, PresetAsk}, // KIN-436: requiring CI only tightens
	} {
		if got := c.a.Preset(); got != c.want {
			t.Errorf("%+v = %s, want %s", c.a, got, c.want)
		}
	}
}

func TestTheStrictestRepositoryDecides(t *testing.T) {
	t.Parallel()
	t1, t2 := time.Unix(1, 0), time.Unix(2, 0)
	p := ProjectAutonomy{
		Project: AutonomySetting{Autonomy: Autonomy{Start: true, Merge: true}, By: "owner", At: t1},
		Repositories: map[string]AutonomySetting{
			"acme/Site": {Autonomy: Autonomy{Start: true}, By: "second", At: t2},
			"acme/lab":  {Autonomy: Autonomy{Start: true, Merge: true, RequireCI: true}, By: "owner", At: t1},
		}}
	for _, c := range []struct {
		name  string
		repos []string
		want  Autonomy
		by    string
	}{
		{"project value", []string{"acme/app"}, Autonomy{Start: true, Merge: true}, "owner"},
		{"override, any case", []string{"ACME/site"}, Autonomy{Start: true}, "second"},
		{"strictest of two", []string{"acme/app", "acme/site"}, Autonomy{Start: true}, "second"},
		{"one that requires CI requires it of all", []string{"acme/lab", "acme/app"}, Autonomy{Start: true, Merge: true, RequireCI: true}, "owner"},
		{"a plan without repositories asks", nil, Autonomy{}, ""},
	} {
		got := p.For(c.repos...)
		if got.Autonomy != c.want || got.By != c.by {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
	if got := (ProjectAutonomy{}).For("acme/app"); got.Autonomy != (Autonomy{}) {
		t.Errorf("no setting must ask: %+v", got)
	}
}

func TestOwnersAnswersAreNotThePolicys(t *testing.T) {
	t.Parallel()
	if (Approval{State: StateApproved, Approver: PolicyApprover}).ByOwner() {
		t.Error("a policy grant is not the Owner's")
	}
	for _, a := range []Approval{
		{State: StateApproved, Approver: "max", ApproverID: "u1"},
		{State: StateApproved, Approver: "max"},                           // the account was deleted later
		{State: StateRejected, Approver: PolicyApprover, ApproverID: "u"}, // a login spelled like the policy
	} {
		if !a.ByOwner() {
			t.Errorf("%+v is the Owner's", a)
		}
	}
}

// KIN-479: the CLI permission bypass is off by default, is no level of the presets, and of several repositories the
// strictest decides: all of them must allow it.
func TestBypassIsOffByDefaultAndTheStrictestRepositoryDecides(t *testing.T) {
	t.Parallel()
	if (Autonomy{}).Bypass {
		t.Fatal("the zero value bypasses")
	}
	if got := (Autonomy{Start: true, Merge: true, Bypass: true}).Preset(); got != PresetDev {
		t.Fatalf("preset with the bypass = %s, want dev", got)
	}
	if got := (Autonomy{Bypass: true}).Preset(); got != PresetAsk {
		t.Fatalf("bypass alone = %s, want ask", got)
	}
	p := ProjectAutonomy{
		Project:      AutonomySetting{Autonomy: Autonomy{Bypass: true}, At: time.Unix(1, 0)},
		Repositories: map[string]AutonomySetting{"acme/lab": {Autonomy: Autonomy{}, At: time.Unix(2, 0)}},
	}
	if !p.For("acme/site").Bypass {
		t.Fatal("the project's bypass does not apply to a repository without its own setting")
	}
	if p.For("acme/site", "acme/LAB").Bypass || p.For("acme/lab").Bypass {
		t.Fatal("a repository that does not allow the bypass got it")
	}
	if (ProjectAutonomy{}).For().Bypass {
		t.Fatal("no repository bypasses")
	}
}

// KIN-482: taking the agent's recommended option is off by default (the step waits for the owner), is no level of the
// presets, and of several repositories the strictest decides.
func TestAutoDecideIsOffByDefaultAndTheStrictestRepositoryDecides(t *testing.T) {
	t.Parallel()
	if (Autonomy{}).AutoDecide {
		t.Fatal("the zero value takes the recommendation")
	}
	if got := (Autonomy{AutoDecide: true}).Preset(); got != PresetAsk {
		t.Fatalf("auto-decide alone = %s, want ask", got)
	}
	if got := (Autonomy{Start: true, Merge: true, AutoDecide: true}).Preset(); got != PresetDev {
		t.Fatalf("preset with auto-decide = %s, want dev", got)
	}
	p := ProjectAutonomy{
		Project:      AutonomySetting{Autonomy: Autonomy{AutoDecide: true}, At: time.Unix(1, 0)},
		Repositories: map[string]AutonomySetting{"acme/lab": {Autonomy: Autonomy{}, At: time.Unix(2, 0)}},
	}
	if !p.For("acme/site").AutoDecide || p.For("acme/site", "acme/LAB").AutoDecide || (ProjectAutonomy{}).For().AutoDecide {
		t.Fatal("the strictest repository does not decide")
	}
}
