package app

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func runIssue(t *testing.T, s *Service, agent string, p auth.Principal) YouTrackIssueStart {
	t.Helper()
	out, err := s.StartForYouTrackIssue(t.Context(), YouTrackIssueRun{ProjectID: "p1", IssueID: "SHOP-1", Title: "SHOP-1: Pay by card", Repository: "acme/web",
		Agent: agent, Plan: p == admin, Principal: p})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestIssueHasOneTaskUntilItEnds(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	first := runIssue(t, e.svc, "codex", admin)
	if !first.Created || !first.Planned || first.Active {
		t.Fatalf("first run: %+v", first)
	}
	task, _ := e.repo.Task(t.Context(), first.TaskID)
	if task.CreatedBy != "admin" || task.Repository != "acme/web" || task.Agent != "codex" || task.YouTrackIssue != "SHOP-1" || task.State != domain.TaskAnalyzing {
		t.Fatalf("task %+v", task)
	}
	if again := runIssue(t, e.svc, "", admin); again != (YouTrackIssueStart{TaskID: first.TaskID, Active: true}) {
		t.Fatalf("second run: %+v", again)
	}
	e.finish(t, first.TaskID, domain.TaskFailed)
	if retry := runIssue(t, e.svc, "", admin); retry.TaskID != first.TaskID || retry.Created || !retry.Planned {
		t.Fatalf("a failed task: %+v", retry)
	}
	e.finish(t, first.TaskID, domain.TaskCancelled)
	next := runIssue(t, e.svc, "", admin)
	if !next.Created || next.TaskID == first.TaskID || next.Replaced != first.TaskID {
		t.Fatalf("after a cancelled task: %+v", next)
	}
	if got, err := e.svc.TaskForIssue(t.Context(), "p1", "SHOP-1"); err != nil || got.ID != next.TaskID {
		t.Fatalf("the issue's task is %s, %v", got.ID, err)
	}
}

func TestMemberRunsAnIssueWithoutPlanningIt(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	out := runIssue(t, e.svc, "", member)
	if !out.Created || out.Planned {
		t.Fatalf("%+v", out)
	}
	if again := runIssue(t, e.svc, "codex", member); !again.Waits || again.Active {
		t.Fatalf("a member changes a waiting task: %+v", again)
	}
	if by := runIssue(t, e.svc, "", admin); by.TaskID != out.TaskID || !by.Planned || by.Created {
		t.Fatalf("the admin plans it: %+v", by)
	}
	e.svc.Planning = nil
	if _, err := e.svc.StartForYouTrackIssue(t.Context(), YouTrackIssueRun{ProjectID: "p1", IssueID: "SHOP-2", Title: "x", Plan: true, Principal: admin}); !errors.Is(err, ErrPlannerUnavailable) {
		t.Fatalf("without a planner: %v", err)
	}
	if _, err := e.svc.TaskForIssue(t.Context(), "p1", "SHOP-2"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a refused run leaves a task: %v", err)
	}
}

func TestChosenAgentComesFirstOnlyWherePermitted(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	runIssue(t, e.svc, "codex", admin)
	if a := e.assigned(t); a.Agent != "codex" {
		t.Fatalf("the planner runs with %s", a.Agent)
	}
	route := AgentRoute{Chain: []domain.AgentChoice{{Agent: "claude", Model: "a"}, {Agent: "claude", Model: "b"}, {Agent: "codex"}}}
	if got := route.prefer("codex").Chain; got[0].Agent != "codex" || got[1].Model != "a" {
		t.Fatalf("%+v", got)
	}
	if route.Chain[0].Agent != "claude" {
		t.Fatal("the shared route is changed")
	}
	only := AgentRoute{Chain: []domain.AgentChoice{{Agent: "claude"}}}
	if got := only.prefer("codex").Chain; !reflect.DeepEqual(got, only.Chain) {
		t.Fatalf("a CLI the project does not permit: %+v", got)
	}
}

func TestAgentOffersSayWhyNot(t *testing.T) {
	t.Parallel()
	noAI := cliRunner("r1", "claude")
	noAI.NoAI = true
	for name, c := range map[string]struct {
		pool      []Candidate
		cool      map[string]time.Time
		signedOut bool
		want      string
	}{
		"available":                {[]Candidate{cliRunner("r1", "claude")}, nil, false, ""},
		"nothing connected":        {nil, nil, false, OfferNoMachine},
		"not on the machines":      {[]Candidate{cliRunner("r1", "codex")}, nil, false, OfferNotInstalled},
		"limit":                    {[]Candidate{cliRunner("r1", "claude")}, map[string]time.Time{"r1/claude": time.Now().Add(time.Hour)}, false, OfferLimit},
		"another machine is free":  {[]Candidate{cliRunner("r1", "claude"), cliRunner("r2", "claude")}, map[string]time.Time{"r1/claude": time.Now().Add(time.Hour)}, false, ""},
		"billing or login":         {[]Candidate{cliRunner("r1", "claude")}, map[string]time.Time{"r1/claude": parkedUntil}, false, OfferSignedOut},
		"the machine says so":      {[]Candidate{cliRunner("r1", "claude")}, nil, true, OfferSignedOut},
		"address is not confirmed": {[]Candidate{noAI}, nil, false, OfferAddressCheck},
	} {
		e := newPlannerEnv()
		e.pool.set("p1", c.pool...)
		e.router.set(func(r *fakeRouter) {
			r.chains = map[string][]domain.AgentChoice{"planner": {{Agent: "claude"}}}
			r.cooling = c.cool
		})
		got, err := e.svc.AgentOffers(t.Context(), "p1", []string{"claude", "codex"}, func(string, string) bool { return c.signedOut })
		want := []AgentOffer{{Agent: "claude", Available: c.want == "", Reason: c.want}, {Agent: "codex", Reason: OfferNotAllowed}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}
