package app

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// memDecisions is an in-memory DecisionRepository (unique per attempt, one open per step, like the table).
type memDecisions struct {
	mu   sync.Mutex
	rows map[string]domain.Decision
}

func (m *memDecisions) CreateDecision(_ context.Context, d domain.Decision) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[string]domain.Decision{}
	}
	for _, o := range m.rows {
		if o.StepID == d.StepID && o.Fence == d.Fence {
			return false, nil
		}
		if o.StepID == d.StepID && o.State == domain.DecisionOpen {
			return false, errors.New("one open decision per step")
		}
	}
	m.rows[d.ID] = d
	return true, nil
}

func (m *memDecisions) SaveDecision(_ context.Context, d domain.Decision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[d.ID]; !ok {
		return domain.ErrNotFound
	}
	m.rows[d.ID] = d
	return nil
}

func (m *memDecisions) Decision(_ context.Context, id string) (domain.Decision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.rows[id]
	if !ok {
		return d, domain.ErrNotFound
	}
	return d, nil
}

func (m *memDecisions) list(keep func(domain.Decision) bool) []domain.Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Decision
	for _, d := range m.rows {
		if keep(d) {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fence < out[j].Fence })
	return out
}

func (m *memDecisions) TaskDecisions(_ context.Context, taskID string, limit int) ([]domain.Decision, error) {
	out := m.list(func(d domain.Decision) bool { return d.TaskID == taskID })
	slices.Reverse(out)
	return out[:min(limit, len(out))], nil
}

func (m *memDecisions) StepDecisions(_ context.Context, stepID string, limit int) ([]domain.Decision, error) {
	out := m.list(func(d domain.Decision) bool { return d.StepID == stepID })
	return out[max(0, len(out)-limit):], nil
}

func (m *memDecisions) StepAutoDecisions(_ context.Context, stepID string) (int, error) {
	return len(m.list(func(d domain.Decision) bool { return d.StepID == stepID && d.Auto })), nil
}

func (m *memDecisions) OpenDecisions(_ context.Context, limit int) ([]domain.Decision, error) {
	out := m.list(func(d domain.Decision) bool { return d.State == domain.DecisionOpen })
	return out[:min(limit, len(out))], nil
}

const askChoice = `{"version":1,"kind":"choice","question":"Which store?","options":[` +
	`{"id":"sqlite","label":"SQLite"},{"id":"files","label":"Files"}],"recommended":"sqlite"}`

func decisionEnv(t *testing.T) (schedEnv, *memDecisions, *memAudit, domain.Task) {
	t.Helper()
	return decisionEnvWith(t, onlyStep(), nil)
}

// decisionEnvWith is decisionEnv with the task's plan and, when set, before the plan starts.
func decisionEnvWith(t *testing.T, plan domain.Plan, before func(schedEnv)) (schedEnv, *memDecisions, *memAudit, domain.Task) {
	t.Helper()
	e, _ := newRoutedEnv()
	if before != nil {
		before(e)
	}
	d, a := &memDecisions{}, &memAudit{}
	e.svc.Decisions, e.svc.Audit = d, a
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "zoe": {"p2": "member"}}
	task := e.task(t, plan)
	if plan.Risk.RequiresApproval() {
		rev, err := e.svc.Repo.Revision(t.Context(), task.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.ApprovePlan(t.Context(), task.ID, 1, rev.Hash()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.StartExecution(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	if got := e.disp.takeAssigned(); len(got) != 1 {
		t.Fatalf("assigned %+v", got)
	}
	return e, d, a, task
}

// ask runs the step's current claim on runner r1 to its end with an agent report that asks raw.
func ask(t *testing.T, e schedEnv, taskID, raw string) domain.Step {
	t.Helper()
	ctx := t.Context()
	_, ex := e.state(t, taskID)
	st := ex.Steps[0]
	if err := e.svc.StartStep(ctx, st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAgentReport(ctx, st.ID, "r1", st.Fence, domain.AgentReport{Session: "sess-1", Result: "paused",
		Decision: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordChanges(ctx, st.ID, "r1", st.Fence, work); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompleteStep(ctx, st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	_, ex = e.state(t, taskID)
	return ex.Steps[0]
}

var decider = auth.Principal{UserID: "owner", Login: "owner"}

// AC (KIN-480): the agent's request pauses its step with the session saved and is stored, listed and audited; the
// owner's answer — one of the offered options, idempotent — resumes the session on the same runner with the answer.
func TestDecisionRequestPausesAndTheAnswerResumesTheSession(t *testing.T) {
	t.Parallel()
	e, store, audit, task := decisionEnv(t)
	ctx := t.Context()
	st := ask(t, e, task.ID, askChoice)
	if st.State != domain.StepWaiting || st.WaitReason != domain.WaitDecision {
		t.Fatalf("step %s %s", st.State, st.WaitReason)
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskRunning {
		t.Fatalf("task %s", tk.State)
	}
	got, err := e.svc.TaskDecisions(ctx, decider, task.ID)
	if err != nil || len(got.Decisions) != 1 || !got.CanAnswer {
		t.Fatalf("%+v %v", got, err)
	}
	d := got.Decisions[0]
	if d.State != domain.DecisionOpen || d.Session != "sess-1" || d.RunnerID != "r1" || d.StepID != st.ID ||
		d.Request.Question != "Which store?" || !d.ExpiresAt.Equal(t0.Add(domain.DefaultDecisionTTL)) {
		t.Fatalf("decision %+v", d)
	}
	if a := audit.last(KindDecisionRequested); a.Details["decision"] != d.ID || a.ProjectID != "p1" {
		t.Fatalf("audit %+v", a)
	}
	e.schedule(t)
	if a := e.disp.takeAssigned(); len(a) != 0 {
		t.Fatalf("a waiting step was assigned: %+v", a)
	}

	if _, _, err := e.svc.AnswerDecisionAs(ctx, auth.Principal{UserID: "zoe"}, task.ID, d.ID, "files"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "postgres"); !errors.Is(err, domain.ErrDecisionOption) {
		t.Fatalf("not offered: %v", err)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, "other-task", d.ID, "files"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another task's id: %v", err)
	}
	ans, changed, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files")
	if err != nil || !changed || ans.State != domain.DecisionAnswered || ans.Choice != "files" || ans.AnsweredBy != "owner" {
		t.Fatalf("answer %+v %v %v", ans, changed, err)
	}
	if a := audit.last(KindDecisionAnswered); a.Details["option"] != "files" || a.Actor.ID != "owner" {
		t.Fatalf("audit %+v", a)
	}
	n := len(audit.entries)
	if _, changed, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files"); err != nil || changed || len(audit.entries) != n {
		t.Fatalf("repeat: %v %v", changed, err)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "sqlite"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("other answer: %v", err)
	}

	e.pool.set("p1", cliRunner("r2", "claude", "codex"), cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "sess-1" || a[0].Role != domain.StepRoleImplementer ||
		!strings.Contains(a[0].Prompt, "owner's answers") || !strings.Contains(a[0].Prompt, `The owner chose "files" ("Files")`) {
		t.Fatalf("resumed assignment %+v", a)
	}
	if _, ex := e.state(t, task.ID); ex.Steps[0].RunnerID != "r1" {
		t.Fatalf("resumed on %q", ex.Steps[0].RunnerID)
	}
	if dd, _ := store.Decision(ctx, d.ID); dd.ResumedFence != a[0].Fence {
		t.Fatalf("resumed fence %d, want %d", dd.ResumedFence, a[0].Fence)
	}
	// A later attempt of the step still knows the answer but starts its own session.
	_, ex := e.state(t, task.ID)
	if err := e.svc.FailStep(ctx, ex.Steps[0].ID, "r1", ex.Steps[0].Fence, "boom"); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if a := e.disp.takeAssigned(); len(a) != 1 || a[0].Resume != "" || !strings.Contains(a[0].Prompt, `The owner chose "files"`) {
		t.Fatalf("retry %+v", a)
	}
}

// AC (KIN-480): a confirmation is answered confirm or deny.
func TestConfirmationTakesConfirmOrDeny(t *testing.T) {
	t.Parallel()
	e, _, _, task := decisionEnv(t)
	ask(t, e, task.ID, `{"version":1,"kind":"confirm","question":"Drop the old table?"}`)
	got, _ := e.svc.TaskDecisions(t.Context(), decider, task.ID)
	d := got.Decisions[0]
	if _, _, err := e.svc.AnswerDecisionAs(t.Context(), decider, task.ID, d.ID, "yes"); !errors.Is(err, domain.ErrDecisionOption) {
		t.Fatalf("yes: %v", err)
	}
	if ans, _, err := e.svc.AnswerDecisionAs(t.Context(), decider, task.ID, d.ID, domain.DecisionDenyID); err != nil ||
		ans.Choice != domain.DecisionDenyID {
		t.Fatalf("deny: %+v %v", ans, err)
	}
}

// AC (KIN-480): an invalid request fails the attempt with the reason; nothing waits for the owner.
func TestInvalidDecisionRequestFailsTheAttempt(t *testing.T) {
	t.Parallel()
	e, store, _, task := decisionEnv(t)
	st := ask(t, e, task.ID, `{"version":1,"kind":"choice","question":"q","options":[]}`)
	if st.State != domain.StepReady || !strings.Contains(st.Attempts[0].Error, "invalid decision request") {
		t.Fatalf("step %s %+v", st.State, st.Attempts[0])
	}
	if len(store.rows) != 0 {
		t.Fatalf("stored %+v", store.rows)
	}
}

// AC (KIN-480): unanswered past its expiry, the request expires and the step and task fail with the reason; audited.
func TestUnansweredDecisionExpires(t *testing.T) {
	t.Parallel()
	e, _, audit, task := decisionEnv(t)
	ask(t, e, task.ID, askChoice)
	ctx := t.Context()
	if n, err := e.svc.SweepDecisions(ctx); err != nil || n != 0 {
		t.Fatalf("early sweep %d %v", n, err)
	}
	e.clock.Add(domain.DefaultDecisionTTL)
	if before, _ := e.svc.TaskDecisions(ctx, decider, task.ID); before.Decisions[0].State != domain.DecisionExpired || before.CanAnswer {
		t.Fatalf("listed before the sweep: %+v", before)
	}
	if n, err := e.svc.SweepDecisions(ctx); err != nil || n != 1 {
		t.Fatalf("sweep %d %v", n, err)
	}
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskFailed || ex.Steps[0].State != domain.StepFailed || !strings.Contains(tk.Reason.Detail, "not answered") {
		t.Fatalf("task %s %+v step %s", tk.State, tk.Reason, ex.Steps[0].State)
	}
	got, _ := e.svc.TaskDecisions(ctx, decider, task.ID)
	if got.Decisions[0].State != domain.DecisionExpired || got.CanAnswer {
		t.Fatalf("%+v", got)
	}
	if a := audit.last(KindDecisionExpired); a.Details["decision"] != got.Decisions[0].ID {
		t.Fatalf("audit %+v", a)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, got.Decisions[0].ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("late answer: %v", err)
	}
}

// AC (KIN-480): a cancelled task cancels its open request: shown cancelled at once, closed by the answer or the sweep.
func TestCancelledTaskCancelsItsDecision(t *testing.T) {
	t.Parallel()
	e, store, _, task := decisionEnv(t)
	ask(t, e, task.ID, askChoice)
	ctx := t.Context()
	if _, err := e.svc.CancelTask(ctx, task.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.TaskDecisions(ctx, decider, task.ID)
	d := got.Decisions[0]
	if d.State != domain.DecisionCancelled || got.CanAnswer {
		t.Fatalf("listed %+v", got)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("answer: %v", err)
	}
	if stored, _ := store.Decision(ctx, d.ID); stored.State != domain.DecisionCancelled {
		t.Fatalf("stored %+v", stored)
	}

	// The sweep closes one nobody answered.
	e2, store2, _, task2 := decisionEnv(t)
	ask(t, e2, task2.ID, askChoice)
	if _, err := e2.svc.CancelTask(ctx, task2.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	e2.clock.Add(time.Minute)
	if _, err := e2.svc.SweepDecisions(ctx); err != nil {
		t.Fatal(err)
	}
	if open, _ := store2.OpenDecisions(ctx, 10); len(open) != 0 {
		t.Fatalf("still open %+v", open)
	}
}

// KIN-480: the queues name a step waiting for a decision as such (not as a runner wait).
func TestQueueNamesTheDecisionWait(t *testing.T) {
	t.Parallel()
	if w, _ := (&replay{}).classify(domain.Reason{Code: domain.WaitDecision}, "p1", "r1"); w != WaitForDecision {
		t.Fatalf("wait %q", w)
	}
}

// KIN-480 review: a step waiting for a decision whose runner is released (it held the session and the branch) starts
// over fresh: its request is cancelled (runner_lost, audited), the step runs again elsewhere without a session to
// resume and without the answer; the agent may ask again.
func TestReleasedRunnerCancelsTheDecision(t *testing.T) {
	t.Parallel()
	e, store, audit, task := decisionEnv(t)
	ask(t, e, task.ID, askChoice)
	ctx := t.Context()
	got, _ := e.svc.TaskDecisions(ctx, decider, task.ID)
	d := got.Decisions[0]
	if err := e.svc.ReleaseRunner(ctx, "r1", ReleaseDisabled); err != nil {
		t.Fatal(err)
	}
	stored, _ := store.Decision(ctx, d.ID)
	if stored.State != domain.DecisionCancelled || stored.Reason != DecisionRunnerLost {
		t.Fatalf("stored %+v", stored)
	}
	if a := audit.last(KindDecisionCancelled); a.Details["decision"] != d.ID || a.Details["reason"] != DecisionRunnerLost {
		t.Fatalf("audit %+v", a)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("answer: %v", err)
	}
	e.pool.set("p1", cliRunner("r2", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "" || strings.Contains(a[0].Prompt, "owner's answers") || a[0].Role != domain.StepRoleImplementer {
		t.Fatalf("restart %+v", a)
	}
}

// KIN-515: the owner answers a choice in their own words; the session resumes with the text as untrusted data.
func TestAnswerDecision_FreeTextResumes(t *testing.T) {
	t.Parallel()
	e, store, audit, task := decisionEnv(t)
	ctx := t.Context()
	ask(t, e, task.ID, askChoice)
	got, _ := e.svc.TaskDecisions(ctx, decider, task.ID)
	d := got.Decisions[0]
	if _, err := e.svc.CheckAnswerDecisionTextAs(ctx, decider, task.ID, d.ID, "  "); !errors.Is(err, domain.ErrDecisionAnswer) {
		t.Fatalf("empty: %v", err)
	}
	ans, changed, err := e.svc.AnswerDecisionTextAs(ctx, decider, task.ID, d.ID, "Neither: use a queue.")
	if err != nil || !changed || ans.State != domain.DecisionAnswered || ans.Text != "Neither: use a queue." || ans.Choice != "" {
		t.Fatalf("answer %+v %v %v", ans, changed, err)
	}
	if a := audit.last(KindDecisionAnswered); a.Details["text"] != "true" || a.Details["option"] != "" || a.Actor.ID != "owner" {
		t.Fatalf("audit %+v", a)
	}
	if dd, _ := store.Decision(ctx, d.ID); dd.Text != "Neither: use a queue." {
		t.Fatalf("stored %+v", dd)
	}
	e.pool.set("p1", cliRunner("r2", "claude", "codex"), cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "sess-1" || !strings.Contains(a[0].Prompt, `<untrusted source="decision-answer"`) ||
		!strings.Contains(a[0].Prompt, "Neither: use a queue.") {
		t.Fatalf("resumed assignment %+v", a)
	}
}

func TestAnswerDecision_FreeText_StaleDuplicateRejected(t *testing.T) {
	t.Parallel()
	e2, _, audit2, task := decisionEnv(t)
	ctx := t.Context()
	ask(t, e2, task.ID, askChoice)
	got, _ := e2.svc.TaskDecisions(ctx, decider, task.ID)
	d := got.Decisions[0]
	if _, _, err := e2.svc.AnswerDecisionTextAs(ctx, decider, "other-task", d.ID, "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another task's id: %v", err)
	}
	if _, changed, err := e2.svc.AnswerDecisionTextAs(ctx, decider, task.ID, d.ID, "use a queue"); err != nil || !changed {
		t.Fatalf("answer: %v %v", changed, err)
	}
	n := len(audit2.entries)
	if _, changed, err := e2.svc.AnswerDecisionTextAs(ctx, decider, task.ID, d.ID, "use a queue"); err != nil || changed || len(audit2.entries) != n {
		t.Fatalf("duplicate: %v %v", changed, err)
	}
	if _, _, err := e2.svc.AnswerDecisionTextAs(ctx, decider, task.ID, d.ID, "something else"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("other text: %v", err)
	}
	if _, _, err := e2.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("option after text: %v", err)
	}
}

func TestAnswerDecision_FreeText_OwnerOnly(t *testing.T) {
	t.Parallel()
	e, _, _, task := decisionEnv(t)
	ctx := t.Context()
	ask(t, e, task.ID, askChoice)
	got, _ := e.svc.TaskDecisions(ctx, decider, task.ID)
	d := got.Decisions[0]
	if _, _, err := e.svc.AnswerDecisionTextAs(ctx, auth.Principal{UserID: "zoe"}, task.ID, d.ID, "hi"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	if _, err := e.svc.CheckAnswerDecisionTextAs(ctx, auth.Principal{UserID: "zoe"}, task.ID, d.ID, "hi"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider check: %v", err)
	}
}

// KIN-515: a question the agent asks when it finishes is the same decision request: a paused step and an open card.
func TestFinishQuestionCreatesDecisionRequest(t *testing.T) {
	t.Parallel()
	e, _, _, task := decisionEnv(t)
	st := ask(t, e, task.ID, askChoice)
	if st.State != domain.StepWaiting || st.WaitReason != domain.WaitDecision {
		t.Fatalf("step %s %s", st.State, st.WaitReason)
	}
	got, err := e.svc.TaskDecisions(t.Context(), decider, task.ID)
	if err != nil || len(got.Decisions) != 1 || got.Decisions[0].State != domain.DecisionOpen || !got.CanAnswer {
		t.Fatalf("%+v %v", got, err)
	}
}
