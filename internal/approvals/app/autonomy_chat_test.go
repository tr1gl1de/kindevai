package app

import (
	"errors"
	"reflect"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

var full = domain.Autonomy{Start: true, Merge: true, ReleasePR: true}

func (e autoEnv) chat(t *testing.T, in ChatLevelInput) ChatLevelChange {
	t.Helper()
	c, err := e.svc.SetAutonomyLevelFromChat(t.Context(), owner, "p1", in)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e autoEnv) chatAudit() []map[string]string {
	var out []map[string]string
	for _, a := range e.audit.entries {
		if a.Kind == KindAutonomyUpdated && a.Details["source"] == AutonomySourceChat {
			out = append(out, a.Details)
		}
	}
	return out
}

// Only the platform Owner changes the level from the chat; anybody else changes and learns nothing.
func TestChatLevelIsTheOwnersOnly(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	e.set(t, full)
	before, entries := e.store.projects["p1"], len(e.audit.entries)
	stranger := auth.Principal{UserID: "u-x", Login: "x"}
	for _, p := range []auth.Principal{admin, member, stranger, {}} {
		for _, l := range []domain.Level{domain.LevelFull, domain.LevelReview} {
			in := ChatLevelInput{Level: l}
			_, err1 := e.svc.SetAutonomyLevelFromChat(ctx, p, "p1", in)
			_, err2 := e.svc.CheckAutonomyLevelFromChat(ctx, p, "p1", in)
			_, err3 := e.svc.AutonomyLevelFromChat(ctx, p, "p1", l)
			for i, err := range []error{err1, err2, err3} {
				if !errors.Is(err, domain.ErrForbidden) {
					t.Errorf("%q → %s, call %d: %v", p.Login, l, i, err)
				}
			}
		}
	}
	if !reflect.DeepEqual(e.store.projects["p1"], before) || len(e.audit.entries) != entries {
		t.Error("something changed")
	}
	if _, err := e.svc.SetAutonomyLevelFromChat(ctx, owner, "nope", ChatLevelInput{Level: domain.LevelReview}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}

// The chat offers review and full: no custom level, no preset, no switch by another name.
func TestChatLevelIsOneOfAClosedList(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	for _, l := range []domain.Level{"", domain.LevelCustom, "main", "dev", "FULL", "full ", "bypass"} {
		var ve *domain.ValidationError
		if _, err := e.svc.SetAutonomyLevelFromChat(t.Context(), owner, "p1", ChatLevelInput{Level: l}); !errors.As(err, &ve) || ve.Field != "level" {
			t.Errorf("%q: %v", l, err)
		}
		if _, err := e.svc.AutonomyLevelFromChat(t.Context(), owner, "p1", l); !errors.As(err, &ve) {
			t.Errorf("preview of %q: %v", l, err)
		}
	}
	if len(e.store.projects) != 0 || len(e.audit.entries) != 0 {
		t.Error("something changed")
	}
}

// Widening is refused until every warning the project has was shown and confirmed; nothing is stored before.
func TestChatWideningNeedsTheWarningsConfirmed(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	public := true
	e.facts.repos = []RepositoryFact{{Name: "api", Public: &public}, {Name: "web"}}
	e.facts.external = true
	all := []domain.Exposure{domain.ExposurePublicRepository, domain.ExposureUnknownVisibility, domain.ExposureExternalTracker}

	pre, err := e.svc.AutonomyLevelFromChat(ctx, owner, "p1", domain.LevelFull)
	if err != nil || !pre.Widens || !pre.Changed || pre.From != domain.LevelReview || pre.To != domain.LevelFull ||
		!reflect.DeepEqual(pre.Warnings, all) {
		t.Fatalf("preview: %+v %v", pre, err)
	}
	var ex *ExposureError
	in := ChatLevelInput{Level: domain.LevelFull}
	if _, err := e.svc.SetAutonomyLevelFromChat(ctx, owner, "p1", in); !errors.As(err, &ex) || len(ex.Missing) != 3 {
		t.Fatalf("unconfirmed: %v", err)
	}
	in.Acknowledged = all[:2]
	if _, err := e.svc.CheckAutonomyLevelFromChat(ctx, owner, "p1", in); !errors.As(err, &ex) ||
		!reflect.DeepEqual(ex.Missing, all[2:]) {
		t.Fatalf("partly confirmed: %v", err)
	}
	if _, err := e.svc.SetAutonomyLevelFromChat(ctx, owner, "p1", in); !errors.As(err, &ex) {
		t.Fatalf("partly confirmed: %v", err)
	}
	if len(e.store.projects) != 0 || len(e.audit.entries) != 0 {
		t.Fatal("a refused widening changed something")
	}
	in.Acknowledged = all
	if _, err := e.svc.CheckAutonomyLevelFromChat(ctx, owner, "p1", in); err != nil || len(e.store.projects) != 0 {
		t.Fatalf("a check must pass and store nothing: %v", err)
	}
	c := e.chat(t, in)
	if !c.Changed || !c.Widens || e.store.projects["p1"].Project.Autonomy != full {
		t.Fatalf("confirmed: %+v, stored %+v", c, e.store.projects["p1"].Project)
	}
	if got := e.chatAudit(); len(got) != 1 || got[0]["warningsShown"] != "public_repository, unknown_visibility, external_tracker" {
		t.Errorf("audit %v", got)
	}
	// Switching off asks for nothing, whatever the project exposes.
	if c := e.chat(t, ChatLevelInput{Level: domain.LevelReview}); !c.Changed || c.Widens || len(c.Warnings) != 0 {
		t.Errorf("off: %+v", c)
	}
	if got := e.store.projects["p1"].Project.Level(); got != domain.LevelReview {
		t.Errorf("level %s", got)
	}
}

// The chat changes the level and nothing else: CI, the CLI permission bypass, the agent's recommendation, members'
// tasks, the pause and a repository's own setting stay what the settings page made them.
func TestChatLevelTouchesNothingButTheLevel(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	yes := true
	rest := domain.Autonomy{Start: true, RequireCI: true, Bypass: true, AutoDecide: true}
	own := domain.Autonomy{Start: true, RequireCI: true}
	if _, err := e.svc.SetAutonomy(ctx, owner, "p1", AutonomyInput{Project: rest, MemberTasks: &yes,
		Repositories: map[string]domain.Autonomy{"web": own}, Acknowledged: []domain.Exposure{domain.ExposureCLIPermissionBypass}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetPause(ctx, owner, "p1", true); err != nil {
		t.Fatal(err)
	}
	permit, webWas := e.store.permits["p1"], e.store.projects["p1"].Repositories["web"]
	check := func(step string, want domain.Autonomy) {
		t.Helper()
		got := e.store.projects["p1"]
		if got.Project.Autonomy != want {
			t.Errorf("%s: project %+v", step, got.Project.Autonomy)
		}
		if !reflect.DeepEqual(got.Repositories, map[string]domain.AutonomySetting{"web": webWas}) {
			t.Errorf("%s: repositories %+v", step, got.Repositories)
		}
		if e.store.permits["p1"] != permit || e.store.pauses["p1"] == nil {
			t.Errorf("%s: the members' permit or the pause changed", step)
		}
	}
	e.chat(t, ChatLevelInput{Level: domain.LevelFull})
	wantFull := rest
	wantFull.Merge, wantFull.ReleasePR = true, true
	check("full", wantFull)
	e.chat(t, ChatLevelInput{Level: domain.LevelReview})
	check("review", rest)
	if len(e.wf.revoked) != 1 { // the pause's own; the chat keeps the bypass, so it revokes nothing
		t.Errorf("revoked %v", e.wf.revoked)
	}
}

// Switching off also takes the merge and the release PR from repositories with a setting of their own, so that
// nothing in the project merges by itself afterwards; switching on again does not give them back.
func TestChatSwitchingOffTightensRepositories(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	webOwn := domain.Autonomy{Start: true, Merge: true, ReleasePR: true, RequireCI: true, AutoDecide: true}
	if _, err := e.svc.SetAutonomy(ctx, owner, "p1", AutonomyInput{Project: full,
		Repositories: map[string]domain.Autonomy{"web": webOwn, "api": {Start: true, RequireCI: true}}}); err != nil {
		t.Fatal(err)
	}
	apiWas := e.store.projects["p1"].Repositories["api"]
	second := auth.Principal{UserID: "u-2", Login: "second", Owner: true}
	c, err := e.svc.SetAutonomyLevelFromChat(ctx, second, "p1", ChatLevelInput{Level: domain.LevelReview})
	if err != nil || !reflect.DeepEqual(c.Tightened, []string{"web"}) {
		t.Fatalf("%+v %v", c, err)
	}
	got := e.store.projects["p1"]
	web := got.Repositories["web"]
	if want := (domain.Autonomy{Start: true, RequireCI: true, AutoDecide: true}); web.Autonomy != want || web.By != "second" {
		t.Errorf("web: %+v", web)
	}
	if got.Repositories["api"] != apiWas {
		t.Errorf("a repository that merged nothing changed: %+v", got.Repositories["api"])
	}
	for _, repo := range []string{"api", "web"} {
		if s := got.For(repo); s.Merge || s.ReleasePR {
			t.Errorf("%s still merges by itself: %+v", repo, s.Autonomy)
		}
	}
	// A project already "With review" whose repository merges by its own setting is tightened too.
	if _, err := e.svc.SetAutonomy(ctx, owner, "p1", AutonomyInput{Project: domain.Autonomy{Start: true},
		Repositories: map[string]domain.Autonomy{"web": webOwn}}); err != nil {
		t.Fatal(err)
	}
	c = e.chat(t, ChatLevelInput{Level: domain.LevelReview})
	if !c.Changed || c.From != domain.LevelReview || !reflect.DeepEqual(c.Tightened, []string{"web"}) {
		t.Errorf("a repository of a project with review: %+v", c)
	}
	// Full again: the repository keeps its own, now stricter, setting.
	e.chat(t, ChatLevelInput{Level: domain.LevelFull})
	if s := e.store.projects["p1"].For("web"); s.Merge || s.ReleasePR {
		t.Errorf("switching on loosened a repository's own setting: %+v", s.Autonomy)
	}
}

// Every change from the chat is audited: who, from where, old → new; a change of nothing leaves no entry.
func TestChatLevelChangesAreAudited(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	if _, err := e.svc.SetAutonomy(ctx, owner, "p1", AutonomyInput{Project: domain.Autonomy{Start: true},
		Repositories: map[string]domain.Autonomy{"web": dev}}); err != nil {
		t.Fatal(err)
	}
	e.chat(t, ChatLevelInput{Level: domain.LevelFull})
	if c := e.chat(t, ChatLevelInput{Level: domain.LevelFull}); c.Changed || c.Widens {
		t.Errorf("full twice: %+v", c)
	}
	e.chat(t, ChatLevelInput{Level: domain.LevelReview})
	e.chat(t, ChatLevelInput{Level: domain.LevelReview})
	want := []map[string]string{
		{"source": "chat", "level": "review → full", "project": "start → start + merge into dev + pull request into main"},
		{"source": "chat", "level": "full → review", "project": "start + merge into dev + pull request into main → start",
			"repositories": "web: start + merge into dev → start"},
	}
	if got := e.chatAudit(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit %v", got)
	}
	for _, a := range e.audit.entries {
		if a.Details["source"] != AutonomySourceChat {
			continue
		}
		if a.Actor.ID != owner.UserID || a.ProjectID != "p1" || a.Subject != "project:p1" {
			t.Errorf("entry %+v", a)
		}
	}
	if s := e.store.projects["p1"].Project; s.ByID != owner.UserID || s.By != owner.Login {
		t.Errorf("the setting's author: %+v", s)
	}
}

// A confirmation is for the level the Owner was shown: after a change in between it applies nothing.
func TestChatLevelIsBoundToTheLevelShown(t *testing.T) {
	t.Parallel()
	e := newAutoEnv()
	ctx := t.Context()
	e.set(t, dev) // custom
	before, entries := e.store.projects["p1"], len(e.audit.entries)
	in := ChatLevelInput{Level: domain.LevelFull, From: domain.LevelReview}
	if _, err := e.svc.CheckAutonomyLevelFromChat(ctx, owner, "p1", in); !errors.Is(err, ErrAutonomyChanged) {
		t.Errorf("check: %v", err)
	}
	if _, err := e.svc.SetAutonomyLevelFromChat(ctx, owner, "p1", in); !errors.Is(err, ErrAutonomyChanged) {
		t.Errorf("set: %v", err)
	}
	if !reflect.DeepEqual(e.store.projects["p1"], before) || len(e.audit.entries) != entries {
		t.Error("something changed")
	}
	in.From = domain.LevelCustom
	if c := e.chat(t, in); !c.Changed || c.From != domain.LevelCustom || c.To != domain.LevelFull {
		t.Errorf("%+v", c)
	}
}

// Full from the chat is the same Full as from the settings: L0/L1 merge into dev alone, L2/L3 wait for the Owner.
func TestChatFullStillWaitsForTheOwnerAboveL1(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		risk  domain.Risk
		alone bool
	}{{domain.RiskL1, true}, {domain.RiskL2, false}, {domain.RiskL3, false}} {
		e := newAutoEnv()
		e.chat(t, ChatLevelInput{Level: domain.LevelFull})
		e.submit(t, 1, snapshot(c.risk, "docs"))
		if g := e.merge(t); (g.Basis != "") != c.alone {
			t.Errorf("%s: %+v", c.risk, g)
		}
	}
}
