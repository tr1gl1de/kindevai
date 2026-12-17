package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeClosed records the closed decision requests announced to the chat messages (KIN-498).
type fakeClosed struct {
	mu     sync.Mutex
	closed []DecisionClosed
}

func (f *fakeClosed) DecisionClosed(_ context.Context, e DecisionClosed) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, e)
	return nil
}

func (f *fakeClosed) all() []DecisionClosed {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]DecisionClosed(nil), f.closed...)
}

// pressEnv is a task of plan whose step asked raw, with the closings and the notices recorded.
func pressEnv(t *testing.T, plan domain.Plan, raw string) (schedEnv, *memAudit, domain.Task, domain.Decision, *fakeClosed, *fakeNotifier) {
	t.Helper()
	closed, events := &fakeClosed{}, &fakeNotifier{}
	e, _, audit, task := decisionEnvWith(t, plan, func(e schedEnv) { e.svc.DecisionNotices, e.svc.Notifier = closed, events })
	ask(t, e, task.ID, raw)
	got, err := e.svc.TaskDecisions(t.Context(), decider, task.ID)
	if err != nil || len(got.Decisions) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	return e, audit, task, got.Decisions[0], closed, events
}

func riskyPlan(r domain.Risk) domain.Plan { p := onlyStep(); p.Risk = r; return p }

const askConfirm = `{"version":1,"kind":"confirm","question":"Drop the old table?"}`

func signedBy(want string) func(string) bool { return func(id string) bool { return id == want } }

// AC (KIN-498): the decision notice carries the request's options and offers them as buttons only for a choice on an
// L0/L1 plan; L2/L3 and confirmations only open the task.
func TestTheDecisionNoticeOffersButtonsOnlyWhereNoStepUpIsNeeded(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		plan domain.Plan
		raw  string
		want bool
	}{
		"L1 choice":    {onlyStep(), askChoice, true},
		"L0 choice":    {riskyPlan(domain.RiskL0), askChoice, true},
		"L2 choice":    {riskyPlan(domain.RiskL2), askChoice, false},
		"L3 choice":    {riskyPlan(domain.RiskL3), askChoice, false},
		"confirmation": {onlyStep(), askConfirm, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, _, d, _, events := pressEnv(t, c.plan, c.raw)
			n := events.of(EventDecision)
			if len(n) != 1 || n[0].Decision == nil || n[0].Decision.ID != d.ID {
				t.Fatalf("notice %+v", n)
			}
			if got := n[0].Decision; got.InChat != c.want || len(got.Options) != len(d.Request.Options) ||
				got.Options[0] != d.Request.Options[0] {
				t.Fatalf("decision notice %+v", got)
			}
		})
	}
}

// AC (KIN-498): a verified press by someone who may work on the task answers the request like the web does — the step
// resumes — audited with channel=telegram, and the chat messages are told who answered what and when.
func TestAChatPressAnswersTheRequestAndIsAudited(t *testing.T) {
	t.Parallel()
	e, audit, task, d, closed, _ := pressEnv(t, onlyStep(), askChoice)
	ctx := t.Context()
	got, changed, err := e.svc.AnswerDecisionInChat(ctx, decider, d.ID, 1, ChannelTelegram, signedBy("files"))
	if err != nil || !changed || got.State != domain.DecisionAnswered || got.Choice != "files" || got.AnsweredBy != "owner" {
		t.Fatalf("answer %+v %v %v", got, changed, err)
	}
	if _, ex := e.state(t, task.ID); ex.Steps[0].State != domain.StepReady {
		t.Fatalf("step %s", ex.Steps[0].State)
	}
	if a := audit.last(KindDecisionAnswered); a.Actor.ID != "owner" || a.Details["option"] != "files" ||
		a.Details["channel"] != ChannelTelegram || a.Details["decision"] != d.ID {
		t.Fatalf("audit %+v", a)
	}
	c := closed.all()
	if len(c) != 1 || c[0].DecisionID != d.ID || c[0].State != domain.DecisionAnswered || c[0].Label != "Files" ||
		c[0].By != "owner" || c[0].Channel != ChannelTelegram || !c[0].At.Equal(t0) {
		t.Fatalf("closed %+v", c)
	}
	// The same press again (a replay, a double tap) changes and records nothing; another option is refused.
	n := len(audit.entries)
	if _, changed, err := e.svc.AnswerDecisionInChat(ctx, decider, d.ID, 1, ChannelTelegram, signedBy("files")); err != nil ||
		changed || len(audit.entries) != n || len(closed.all()) != 1 {
		t.Fatalf("replay: %v %v", changed, err)
	}
	if _, _, err := e.svc.AnswerDecisionInChat(ctx, decider, d.ID, 0, ChannelTelegram, signedBy("sqlite")); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("other option: %v", err)
	}
}

// AC (KIN-498): a press is refused — the request stays open, nothing is recorded — when its signature does not verify
// (another Telegram user, a forged option), on an L2/L3 plan or for a confirmation (step-up or the app is needed), for
// someone who may not work on the task, and for an option the request does not have.
func TestAChatPressIsRefusedWhereTheAppMustDecide(t *testing.T) {
	t.Parallel()
	member := auth.Principal{UserID: "zoe", Login: "zoe"}
	for name, c := range map[string]struct {
		plan   domain.Plan
		raw    string
		who    auth.Principal
		option int
		verify func(string) bool
		want   error
	}{
		"not signed for this user": {onlyStep(), askChoice, decider, 1, func(string) bool { return false }, ErrChatPressRefused},
		"L2 plan":                  {riskyPlan(domain.RiskL2), askChoice, decider, 1, signedBy("files"), ErrAnswerInApp},
		"L3 plan":                  {riskyPlan(domain.RiskL3), askChoice, decider, 1, signedBy("files"), ErrAnswerInApp},
		"confirmation":             {onlyStep(), askConfirm, decider, 0, signedBy(domain.DecisionConfirmID), ErrAnswerInApp},
		"may not work on the task": {onlyStep(), askChoice, member, 1, signedBy("files"), domain.ErrNotFound},
		"no such option":           {onlyStep(), askChoice, decider, 5, signedBy("files"), domain.ErrDecisionOption},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, audit, task, d, closed, _ := pressEnv(t, c.plan, c.raw)
			n := len(audit.entries)
			if _, _, err := e.svc.AnswerDecisionInChat(t.Context(), c.who, d.ID, c.option, ChannelTelegram, c.verify); !errors.Is(err, c.want) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
			got, _ := e.svc.TaskDecisions(t.Context(), decider, task.ID)
			if got.Decisions[0].State != domain.DecisionOpen || len(audit.entries) != n || len(closed.all()) != 0 {
				t.Fatalf("decision %+v, audit %d → %d, closed %+v", got.Decisions[0], n, len(audit.entries), closed.all())
			}
		})
	}
	// An unknown request is not found.
	e, _, _, _, _, _ := pressEnv(t, onlyStep(), askChoice)
	if _, _, err := e.svc.AnswerDecisionInChat(t.Context(), decider, "nope", 0, ChannelTelegram, signedBy("sqlite")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

// AC (KIN-498): a press after the request was answered in the app, expired or was cancelled changes nothing.
func TestAChatPressAfterTheRequestClosedChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	// Answered in the app first: the web answer wins, the press is refused (or a no-op for the same option).
	e, _, task, d, closed, _ := pressEnv(t, onlyStep(), askChoice)
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "sqlite"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.AnswerDecisionInChat(ctx, decider, d.ID, 1, ChannelTelegram, signedBy("files")); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("after the web: %v", err)
	}
	if c := closed.all(); len(c) != 1 || c[0].Channel != ChannelWeb || c[0].Label != "SQLite" {
		t.Fatalf("closed %+v", c)
	}
	// Past its expiry.
	e2, _, _, d2, _, _ := pressEnv(t, onlyStep(), askChoice)
	e2.clock.Add(domain.DefaultDecisionTTL)
	if _, _, err := e2.svc.AnswerDecisionInChat(ctx, decider, d2.ID, 1, ChannelTelegram, signedBy("files")); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("expired: %v", err)
	}
}

// AC (KIN-498): every way a waiting request closes is announced once, so its chat messages lose their buttons: an
// expiry, a cancelled task (the sweep) and a released runner.
func TestEveryClosingOfARequestIsAnnounced(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, _, _, d, closed, _ := pressEnv(t, onlyStep(), askChoice)
	e.clock.Add(domain.DefaultDecisionTTL)
	if _, err := e.svc.SweepDecisions(ctx); err != nil {
		t.Fatal(err)
	}
	if c := closed.all(); len(c) != 1 || c[0].DecisionID != d.ID || c[0].State != domain.DecisionExpired || c[0].By != "" {
		t.Fatalf("expired: %+v", c)
	}

	e2, _, task2, _, closed2, _ := pressEnv(t, onlyStep(), askChoice)
	if _, err := e2.svc.CancelTask(ctx, task2.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	e2.clock.Add(time.Minute)
	if _, err := e2.svc.SweepDecisions(ctx); err != nil {
		t.Fatal(err)
	}
	if c := closed2.all(); len(c) != 1 || c[0].State != domain.DecisionCancelled {
		t.Fatalf("cancelled: %+v", c)
	}

	// An answer in the app is announced too.
	e3, _, task3, d3, closed3, _ := pressEnv(t, onlyStep(), askChoice)
	if _, _, err := e3.svc.AnswerDecisionAs(ctx, decider, task3.ID, d3.ID, "files"); err != nil {
		t.Fatal(err)
	}
	if c := closed3.all(); len(c) != 1 || c[0].State != domain.DecisionAnswered || c[0].Channel != ChannelWeb {
		t.Fatalf("answered: %+v", c)
	}
}

// KIN-498: the Alert Center asks whether a request still waits before announcing it.
func TestDecisionOpenTellsWhetherTheRequestStillWaits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, _, task, d, _, _ := pressEnv(t, onlyStep(), askChoice)
	if open, err := e.svc.DecisionOpen(ctx, d.ID); err != nil || !open {
		t.Fatalf("open %v %v", open, err)
	}
	if open, err := e.svc.DecisionOpen(ctx, "nope"); err != nil || open {
		t.Fatalf("unknown %v %v", open, err)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, d.ID, "files"); err != nil {
		t.Fatal(err)
	}
	if open, err := e.svc.DecisionOpen(ctx, d.ID); err != nil || open {
		t.Fatalf("answered %v %v", open, err)
	}
	e2, _, _, d2, _, _ := pressEnv(t, onlyStep(), askChoice)
	e2.clock.Add(domain.DefaultDecisionTTL)
	if open, err := e2.svc.DecisionOpen(ctx, d2.ID); err != nil || open {
		t.Fatalf("expired %v %v", open, err)
	}
}
