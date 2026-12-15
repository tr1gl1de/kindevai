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
