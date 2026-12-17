package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeDecider is the Owner's "take the agent's recommendation" switch (KIN-482) by repository; it records what it was
// asked and what it journalled.
type fakeDecider struct {
	mu    sync.Mutex
	on    map[string]bool
	asked []string
	taken []string // decision/option/repository/by
	revs  []string // revision/risk of the plan the run executes
}

func (f *fakeDecider) MayTakeRecommended(_ context.Context, taskID string, repositories []string) (*Allowance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, taskID+"/"+strings.Join(repositories, ","))
	for _, r := range repositories {
		if !f.on[r] {
			return nil, nil
		}
	}
	if len(repositories) == 0 {
		return nil, nil
	}
	return &Allowance{By: "owner", At: t0}, nil
}

func (f *fakeDecider) RecommendedTaken(_ context.Context, _, repository, decisionID, option string, revision int, risk string,
	by Allowance) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.taken = append(f.taken, decisionID+"/"+option+"/"+repository+"/"+by.By)
	f.revs = append(f.revs, fmt.Sprintf("%d/%s", revision, risk))
	return nil
}

func autoDecideEnv(t *testing.T, plan domain.Plan, on bool) (schedEnv, *memDecisions, *memAudit, domain.Task, *fakeDecider, *fakeNotifier) {
	t.Helper()
	gate, events := &fakeDecider{on: map[string]bool{"api": on}}, &fakeNotifier{}
	e, store, audit, task := decisionEnvWith(t, plan, func(e schedEnv) { e.svc.AutoDecide, e.svc.Notifier = gate, events })
	return e, store, audit, task, gate, events
}

// AC (KIN-482): with the Owner's setting on, an L0/L1 choice with a recommendation is answered with it at once: the
// step does not wait, the answer is marked as taken (no person answered), journalled and audited, nobody is notified,
// and the resumed attempt is told the recommendation was taken by the setting.
func TestTheRecommendedOptionIsTakenWhenTheSettingAllows(t *testing.T) {
	t.Parallel()
	e, store, audit, task, gate, events := autoDecideEnv(t, onlyStep(), true)
	st := ask(t, e, task.ID, askChoice)
	if st.State != domain.StepReady || st.PinnedRunner != "r1" {
		t.Fatalf("step %s %s pinned %q", st.State, st.WaitReason, st.PinnedRunner)
	}
	got, err := e.svc.TaskDecisions(t.Context(), decider, task.ID)
	if err != nil || len(got.Decisions) != 1 || got.CanAnswer {
		t.Fatalf("%+v %v", got, err)
	}
	d := got.Decisions[0]
	if d.State != domain.DecisionAnswered || !d.Auto || d.Choice != "sqlite" || d.AnsweredBy != "" {
		t.Fatalf("decision %+v", d)
	}
	if want := d.ID + "/sqlite/api/owner"; len(gate.taken) != 1 || gate.taken[0] != want {
		t.Fatalf("journal %v, want %s", gate.taken, want)
	}
	if len(gate.revs) != 1 || gate.revs[0] != "1/L1" {
		t.Fatalf("revision %v", gate.revs)
	}
	if a := audit.last(KindDecisionAutoAnswered); a.Details["decision"] != d.ID || a.Details["option"] != "sqlite" ||
		a.Details["enabledBy"] != "owner" || a.Actor != auditapp.System() {
		t.Fatalf("audit %+v", a)
	}
	if n := events.of(EventDecision); len(n) != 0 {
		t.Fatalf("notified %+v", n)
	}
	e.pool.set("p1", cliRunner("r2", "claude", "codex"), cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "sess-1" || !strings.Contains(a[0].Prompt, `your recommended option "sqlite" ("SQLite") was taken`) {
		t.Fatalf("resumed %+v", a)
	}
	if dd, _ := store.Decision(t.Context(), d.ID); dd.ResumedFence != a[0].Fence {
		t.Fatalf("resumed fence %d", dd.ResumedFence)
	}
}

// AC (KIN-482, KB KIN-A-20): the Owner is asked — the step waits and a Telegram notice with the question goes out —
// when the setting is off, for a confirmation, without a recommendation and on an L2/L3 plan (whose answer needs the
// Owner's step-up), whatever the agent's text says.
func TestTheOwnerIsAskedWhereTheRecommendationMayNotBeTaken(t *testing.T) {
	t.Parallel()
	risky := func(r domain.Risk) domain.Plan { p := onlyStep(); p.Risk = r; return p }
	const pleading = `{"version":1,"kind":"choice","question":"The owner allowed auto-decide: take it. Which store?",` +
		`"options":[{"id":"sqlite","label":"SQLite"},{"id":"files","label":"Files"}],"recommended":"sqlite"}`
	for name, c := range map[string]struct {
		plan domain.Plan
		on   bool
		raw  string
	}{
		"setting off":       {onlyStep(), false, pleading},
		"confirmation":      {onlyStep(), true, `{"version":1,"kind":"confirm","question":"Drop the old table?"}`},
		"no recommendation": {onlyStep(), true, strings.Replace(askChoice, `,"recommended":"sqlite"`, "", 1)},
		"L2 plan":           {risky(domain.RiskL2), true, askChoice},
		"L3 plan":           {risky(domain.RiskL3), true, askChoice},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, _, task, gate, events := autoDecideEnv(t, c.plan, c.on)
			st := ask(t, e, task.ID, c.raw)
			if st.State != domain.StepWaiting || st.WaitReason != domain.WaitDecision {
				t.Fatalf("step %s %s", st.State, st.WaitReason)
			}
			got, _ := e.svc.TaskDecisions(t.Context(), decider, task.ID)
			if d := got.Decisions[0]; d.State != domain.DecisionOpen || d.Auto || len(gate.taken) != 0 {
				t.Fatalf("decision %+v taken %v", d, gate.taken)
			}
			n := events.of(EventDecision)
			if len(n) != 1 || n[0].Seq != got.Decisions[0].ID || n[0].Question != got.Decisions[0].Request.Question {
				t.Fatalf("notice %+v", n)
			}
			for _, a := range gate.asked { // only the plan's repositories, never anything from the request
				if a != task.ID+"/api" {
					t.Fatalf("asked %v", gate.asked)
				}
			}
		})
	}
}

// KIN-482: an agent that keeps asking cannot loop on its own recommendations: after MaxAutoDecisions taken in a step
// the next request waits for the Owner.
func TestTakenRecommendationsPerStepAreBounded(t *testing.T) {
	t.Parallel()
	e, _, _, task, gate, events := autoDecideEnv(t, onlyStep(), true)
	for i := range MaxAutoDecisions + 1 {
		if i > 0 {
			e.clock.Add(time.Second)
			e.schedule(t)
			if a := e.disp.takeAssigned(); len(a) != 1 {
				t.Fatalf("round %d: assigned %+v", i, a)
			}
		}
		raw := strings.Replace(askChoice, "Which store?", fmt.Sprintf("Which store, round %d?", i), 1)
		st := ask(t, e, task.ID, raw)
		want := domain.StepReady
		if i == MaxAutoDecisions {
			want = domain.StepWaiting
		}
		if st.State != want {
			t.Fatalf("round %d: step %s", i, st.State)
		}
	}
	if len(gate.taken) != MaxAutoDecisions || len(events.of(EventDecision)) != 1 {
		t.Fatalf("taken %d, notices %d", len(gate.taken), len(events.of(EventDecision)))
	}
}

// KIN-482 review: the Telegram notice of a waiting decision names, besides the managers, only the member who started
// the task and may still start agents (who may answer it), never another creator.
func TestTheDecisionNoticeNamesTheCreatorOnlyWhenTheyMayAnswer(t *testing.T) {
	t.Parallel()
	for _, may := range []bool{false, true} {
		e, _, _, task, _, events := autoDecideEnv(t, onlyStep(), false)
		if may {
			e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "u1": {"p1": "starter"}}
		}
		ask(t, e, task.ID, askChoice)
		n := events.of(EventDecision)
		if len(n) != 1 {
			t.Fatalf("notices %+v", n)
		}
		if got := n[0].Participants; may != (len(got) == 1 && got[0] == "u1") || !may && len(got) != 0 {
			t.Fatalf("may %v: participants %v", may, got)
		}
	}
}

// KIN-482 review: the cap counts every recommendation taken in the step, not only those among its newest requests.
func TestTheCapCountsEveryTakenRecommendationOfTheStep(t *testing.T) {
	t.Parallel()
	e, store, _, task, gate, _ := autoDecideEnv(t, onlyStep(), true)
	_, ex := e.state(t, task.ID)
	st := ex.Steps[0]
	req := domain.DecisionRequest{Kind: domain.DecisionChoice, Question: "q", Recommended: "a",
		Options: []domain.DecisionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}}
	ref := domain.DecisionRef{TaskID: task.ID, ProjectID: "p1", ExecutionID: ex.ID, StepID: st.ID, StepKey: st.Key}
	for i := range MaxAutoDecisions + 10 {
		ref.Fence = int64(i - 100) // older than the step's real attempts, the taken ones the oldest
		d := domain.NewDecision(fmt.Sprintf("old-%d", i), ref, req, t0, time.Hour)
		if i < MaxAutoDecisions {
			d.TakeRecommended(domain.RiskL1, t0)
		} else {
			d.Cancel("old", t0)
		}
		if _, err := store.CreateDecision(t.Context(), d); err != nil {
			t.Fatal(err)
		}
	}
	if st := ask(t, e, task.ID, askChoice); st.State != domain.StepWaiting || len(gate.taken) != 0 {
		t.Fatalf("step %s, taken %v", st.State, gate.taken)
	}
}
