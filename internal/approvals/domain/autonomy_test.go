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

// KIN-511: two levels in plain words, read off the same stored switches.
func TestLevelMapping(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		a    Autonomy
		want Level
	}{
		{"zero is review", Autonomy{}, LevelReview},
		{"start only is review", Autonomy{Start: true}, LevelReview},
		{"start+merge+release is full", Autonomy{Start: true, Merge: true, ReleasePR: true}, LevelFull},
		{"legacy dev is custom", Autonomy{Start: true, Merge: true}, LevelCustom},
		{"merge without start is custom", Autonomy{Merge: true}, LevelCustom},
		{"release only is custom", Autonomy{ReleasePR: true}, LevelCustom},
	} {
		if got := c.a.Level(); got != c.want {
			t.Errorf("%s: level = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestLevelIgnoresBypassAndRequireCI(t *testing.T) {
	t.Parallel()
	for _, base := range []Autonomy{{}, {Start: true}, {Start: true, Merge: true, ReleasePR: true}, {Start: true, Merge: true}} {
		want := base.Level()
		for _, x := range []Autonomy{{Bypass: true}, {RequireCI: true}, {AutoDecide: true}, {Bypass: true, RequireCI: true, AutoDecide: true}} {
			b := base
			b.Bypass, b.RequireCI, b.AutoDecide = x.Bypass, x.RequireCI, x.AutoDecide
			if got := b.Level(); got != want {
				t.Errorf("%+v: level = %s, want %s", b, got, want)
			}
		}
	}
}

func TestLevelSwitchesRoundTrip(t *testing.T) {
	t.Parallel()
	for _, l := range []Level{LevelReview, LevelFull} {
		if got := LevelSwitches(l).Level(); got != l {
			t.Errorf("%s round-trips to %s", l, got)
		}
	}
	if s := LevelSwitches(LevelReview); !s.Start || s.Merge || s.ReleasePR {
		t.Errorf("review switches = %+v", s)
	}
	if s := LevelSwitches(LevelFull); !s.Start || !s.Merge || !s.ReleasePR {
		t.Errorf("full switches = %+v", s)
	}
}

func TestForOverrideAndStrictestStillDecide(t *testing.T) {
	t.Parallel()
	p := ProjectAutonomy{
		Project:      AutonomySetting{Autonomy: LevelSwitches(LevelFull), At: time.Unix(1, 0)},
		Repositories: map[string]AutonomySetting{"acme/lab": {Autonomy: LevelSwitches(LevelReview), At: time.Unix(2, 0)}},
	}
	if got := p.For("acme/site").Level(); got != LevelFull {
		t.Errorf("project level = %s", got)
	}
	if got := p.For("acme/LAB").Level(); got != LevelReview {
		t.Errorf("override level = %s", got)
	}
	if got := p.For("acme/site", "acme/lab").Level(); got != LevelReview {
		t.Errorf("strictest level = %s", got)
	}
}

// The chat offers a closed list of levels and changes nothing but the level's own switches.
func TestAtLevelChangesOnlyTheLevelsSwitches(t *testing.T) {
	t.Parallel()
	for _, l := range []Level{LevelCustom, "", "main", "FULL", " full"} {
		if ChatLevel(l) {
			t.Errorf("%q must not be offered in the chat", l)
		}
	}
	kept := Autonomy{RequireCI: true, Bypass: true, AutoDecide: true}
	for _, c := range []struct {
		name string
		a    Autonomy
		l    Level
		want Autonomy
	}{
		{"never set → full", Autonomy{}, LevelFull, Autonomy{Start: true, Merge: true, ReleasePR: true}},
		{"full keeps the rest", kept, LevelFull, Autonomy{Start: true, Merge: true, ReleasePR: true, RequireCI: true, Bypass: true, AutoDecide: true}},
		{"full → review", Autonomy{Start: true, Merge: true, ReleasePR: true}, LevelReview, Autonomy{Start: true}},
		{"review keeps the rest", Autonomy{Merge: true, ReleasePR: true, RequireCI: true, Bypass: true, AutoDecide: true}, LevelReview, kept},
		{"review switches nothing on", Autonomy{}, LevelReview, Autonomy{}},
		{"legacy dev → review", Autonomy{Start: true, Merge: true}, LevelReview, Autonomy{Start: true}},
		{"custom is no target", Autonomy{Merge: true}, LevelCustom, Autonomy{Merge: true}},
		{"an unknown level is no target", Autonomy{Merge: true}, "everything", Autonomy{Merge: true}},
	} {
		got := c.a.AtLevel(c.l)
		if got != c.want {
			t.Errorf("%s: %+v", c.name, got)
		}
		if ChatLevel(c.l) && got.Level() != c.l {
			t.Errorf("%s: level %s", c.name, got.Level())
		}
	}
}
