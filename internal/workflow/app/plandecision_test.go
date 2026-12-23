package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// memDiscussion is an in-memory DiscussionRepository.
type memDiscussion struct {
	mu   sync.Mutex
	msgs []domain.DiscussionMessage
}

func (m *memDiscussion) CreateMessage(_ context.Context, msg *domain.DiscussionMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	msg.Version = 1
	m.msgs = append(m.msgs, *msg)
	return nil
}

func (m *memDiscussion) Message(_ context.Context, id string) (domain.DiscussionMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.msgs {
		if x.ID == id {
			return x, nil
		}
	}
	return domain.DiscussionMessage{}, domain.ErrNotFound
}

func (m *memDiscussion) SaveMessage(_ context.Context, msg *domain.DiscussionMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.msgs {
		if m.msgs[i].ID == msg.ID {
			m.msgs[i] = *msg
			return nil
		}
	}
	return domain.ErrNotFound
}

func (m *memDiscussion) Messages(_ context.Context, taskID, _ string, limit int) ([]domain.DiscussionMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.DiscussionMessage
	for _, x := range m.msgs {
		if x.TaskID == taskID {
			out = append(out, x)
		}
	}
	return out[max(0, len(out)-limit):], nil
}

func (m *memDiscussion) CountUserMessages(ctx context.Context, taskID string) (int, error) {
	ms, _ := m.Messages(ctx, taskID, "", 1000)
	n := 0
	for _, x := range ms {
		if x.Role == domain.RoleUser {
			n++
		}
	}
	return n, nil
}

func (m *memDiscussion) UserTurnTimes(context.Context, string, time.Time) ([]time.Time, error) {
	return nil, nil
}

func (m *memDiscussion) MessageByRequestKey(context.Context, string, string, string) (domain.DiscussionMessage, error) {
	return domain.DiscussionMessage{}, domain.ErrNotFound
}

func (m *memDiscussion) ForgetMessageRequestKey(context.Context, string) error { return nil }

func (m *memDiscussion) DiscussionLimits(context.Context) (domain.DiscussionLimits, error) {
	return domain.DefaultDiscussionLimits(), nil
}

func (m *memDiscussion) SetDiscussionLimits(context.Context, domain.DiscussionLimits, string, time.Time) error {
	return nil
}

func (m *memDiscussion) notices(taskID, code string) int {
	ms, _ := m.Messages(context.Background(), taskID, "", 1000)
	n := 0
	for _, x := range ms {
		if x.Notice == code {
			n++
		}
	}
	return n
}

type planEnv struct {
	schedEnv
	store *memDecisions
	audit *memAudit
	disc  *memDiscussion
	plan  *memPlanning
	task  domain.Task
}

// planDecisionEnv: a READY task whose owner asked the planner a question (message m1, run delivered and running on r1).
func planDecisionEnv(t *testing.T) (planEnv, domain.DiscussionMessage, domain.PlanningRun) {
	t.Helper()
	e, r := newRoutedEnv()
	r.set(func(r *fakeRouter) { r.chains[RolePlanner] = []domain.AgentChoice{{Agent: "claude"}} })
	st, au, di, pl := &memDecisions{}, &memAudit{}, &memDiscussion{}, newMemPlanning()
	e.svc.Decisions, e.svc.Audit, e.svc.Discussion, e.svc.Planning = st, au, di, pl
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "zoe": {"p2": "member"}}
	task := e.task(t, onlyStep())
	pe := planEnv{schedEnv: e, store: st, audit: au, disc: di, plan: pl, task: task}
	m, run := pe.ask(t, "Which store should we use?")
	return pe, m, run
}

// ask posts the owner's message and runs its turn up to the CLI's report; the answer is not completed yet.
func (e planEnv) ask(t *testing.T, text string) (domain.DiscussionMessage, domain.PlanningRun) {
	t.Helper()
	ctx := t.Context()
	m, err := e.svc.PostMessage(ctx, decider, e.task.ID, text)
	if err != nil {
		t.Fatal(err)
	}
	run, err := e.plan.PlanningRun(ctx, m.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := run.Assign("r1", domain.AgentChoice{Agent: "claude"}, t0, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := run.Report("r1", run.Fence, "sess-1", "unused"); err != nil {
		t.Fatal(err)
	}
	if err := e.plan.SavePlanningRun(ctx, &run); err != nil {
		t.Fatal(err)
	}
	if err := m.Deliver(t0); err != nil {
		t.Fatal(err)
	}
	if err := e.disc.SaveMessage(ctx, &m); err != nil {
		t.Fatal(err)
	}
	run, _ = e.plan.PlanningRun(ctx, run.ID)
	return m, run
}

func (e planEnv) complete(t *testing.T, run domain.PlanningRun, answer string) error {
	t.Helper()
	run.Result = answer
	return e.svc.Tx.InTx(t.Context(), func(ctx context.Context) error { return e.svc.completeDiscussion(ctx, &run, e.clock.Now()) })
}

func openPlanDecisions(t *testing.T, e planEnv) []domain.Decision {
	t.Helper()
	got, err := e.svc.TaskDecisions(t.Context(), decider, e.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.Decision
	for _, d := range got.Decisions {
		if d.State == domain.DecisionOpen {
			out = append(out, d)
		}
	}
	return out
}

const offered = "Both work.\n\n```decision\n" + askChoice + "\n```\n"

func TestCompleteDiscussion_OfferedOptionsCreateDecision(t *testing.T) {
	t.Parallel()
	e, m, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	open := openPlanDecisions(t, e)
	if len(open) != 1 {
		t.Fatalf("open %+v", open)
	}
	d := open[0]
	if d.StepKey != "planner" || d.StepID != run.StepID() || d.Fence != run.Fence || d.Session != "sess-1" || d.RunnerID != "r1" ||
		d.Request.Kind != domain.DecisionChoice || !d.Planning() {
		t.Fatalf("decision %+v", d)
	}
	ms, _ := e.disc.Messages(t.Context(), e.task.ID, "", 100)
	last := ms[len(ms)-1]
	if last.Role != domain.RoleAssistant || last.ReplyTo != m.ID || strings.Contains(last.Text, "```decision") || !strings.Contains(last.Text, "Both work.") {
		t.Fatalf("answer %+v", last)
	}
	if e.audit.last(KindDecisionRequested).Details["decision"] != d.ID {
		t.Fatalf("audit %+v", e.audit.last(KindDecisionRequested))
	}
}

func TestCompleteDiscussion_BadOptionsBecomeNotice(t *testing.T) {
	t.Parallel()
	e, m, run := planDecisionEnv(t)
	bad := "Pick one.\n\n```decision\n" + strings.Replace(askChoice, `"id":"files"`, `"id":"BAD ID"`, 1) + "\n```\n"
	if err := e.complete(t, run, bad); err != nil {
		t.Fatal(err)
	}
	if len(openPlanDecisions(t, e)) != 0 || e.disc.notices(e.task.ID, domain.NoticeOptionsRejected) != 1 {
		t.Fatal("a bad block must create no decision and say why")
	}
	if got, _ := e.disc.Message(t.Context(), m.ID); got.Status != domain.MessageAnswered {
		t.Fatalf("turn not answered: %s", got.Status)
	}
}

func TestCompleteDiscussion_NoBlockNoDecision(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, "Plain prose."); err != nil || len(openPlanDecisions(t, e)) != 0 {
		t.Fatalf("%v", err)
	}
}

func TestCompleteDiscussion_RepeatedCompletionIsIdempotent(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	_ = e.complete(t, run, offered) // a stale delivery: the message no longer waits for this answer
	if got := openPlanDecisions(t, e); len(got) != 1 {
		t.Fatalf("decisions %d", len(got))
	}
}

func openOne(t *testing.T, e planEnv) domain.Decision {
	t.Helper()
	open := openPlanDecisions(t, e)
	if len(open) != 1 {
		t.Fatalf("open %+v", open)
	}
	return open[0]
}

func TestPlanningDecision_AnswerPostsDiscussionMessageAndResumes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		answer func(e planEnv, d domain.Decision) (domain.Decision, bool, error)
		want   string
	}{
		"option": {func(e planEnv, d domain.Decision) (domain.Decision, bool, error) {
			return e.svc.AnswerDecisionAs(t.Context(), decider, e.task.ID, d.ID, "files")
		}, `"files" (Files)`},
		"words": {func(e planEnv, d domain.Decision) (domain.Decision, bool, error) {
			return e.svc.AnswerDecisionTextAs(t.Context(), decider, e.task.ID, d.ID, "Neither: use a queue.")
		}, "Neither: use a queue."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _, run := planDecisionEnv(t)
			if err := e.complete(t, run, offered); err != nil {
				t.Fatal(err)
			}
			d := openOne(t, e)
			ans, changed, err := tc.answer(e, d)
			if err != nil || !changed || ans.State != domain.DecisionAnswered {
				t.Fatalf("answer %+v %v %v", ans, changed, err)
			}
			ms, _ := e.disc.Messages(t.Context(), e.task.ID, "", 100)
			next := ms[len(ms)-1]
			if next.Role != domain.RoleUser || next.Status != domain.MessagePending || !strings.Contains(next.Text, tc.want) {
				t.Fatalf("next message %+v", next)
			}
			nr, err := e.plan.PlanningRun(t.Context(), next.RunID)
			if err != nil || nr.Session != "sess-1" || nr.SessionRunner != "r1" {
				t.Fatalf("next run %+v %v", nr, err)
			}
			e.pool.set("p1", cliRunner("r1", "claude"))
			if err := e.svc.Tx.InTx(t.Context(), func(ctx context.Context) error { return e.svc.scheduleDiscussionRun(ctx, &nr, e.clock.Now()) }); err != nil {
				t.Fatal(err)
			}
			a := e.disp.takeAssigned()
			if len(a) != 1 || a[0].Resume != "sess-1" || !strings.Contains(a[0].Prompt, `<untrusted source="plan-discussion"`) ||
				!strings.Contains(a[0].Prompt, tc.want) {
				t.Fatalf("assignment %+v", a)
			}
			if e.audit.last(KindDecisionAnswered).Details["decision"] != d.ID {
				t.Fatal("answer not audited")
			}
		})
	}
}

func TestPlanningDecision_OwnerOnly(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	d := openOne(t, e)
	zoe := auth.Principal{UserID: "zoe"}
	if _, _, err := e.svc.AnswerDecisionAs(t.Context(), zoe, e.task.ID, d.ID, "files"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	if _, err := e.svc.CheckAnswerDecisionAs(t.Context(), zoe, e.task.ID, d.ID, "files"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider check: %v", err)
	}
	if _, _, err := e.svc.AnswerDecisionInChat(t.Context(), decider, d.ID, 0, ChannelTelegram, func(string) bool { return true }); !errors.Is(err, ErrAnswerInApp) {
		t.Fatalf("a chat press: %v", err)
	}
}

func TestPlanningDecision_StaleOrDuplicateRejected(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	d := openOne(t, e)
	if _, changed, err := e.svc.AnswerDecisionAs(ctx, decider, e.task.ID, d.ID, "files"); err != nil || !changed {
		t.Fatalf("answer: %v %v", changed, err)
	}
	n := len(e.disc.msgs)
	if _, changed, err := e.svc.AnswerDecisionAs(ctx, decider, e.task.ID, d.ID, "files"); err != nil || changed || len(e.disc.msgs) != n {
		t.Fatalf("duplicate: %v %v (messages %d, was %d)", changed, err, len(e.disc.msgs), n)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, e.task.ID, d.ID, "sqlite"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("a different second answer: %v", err)
	}

	// A newer turn makes an open question stale.
	e2, _, run2 := planDecisionEnv(t)
	if err := e2.complete(t, run2, offered); err != nil {
		t.Fatal(err)
	}
	d2 := openOne(t, e2)
	if _, err := e2.svc.PostMessage(ctx, decider, e2.task.ID, "Actually, tell me about caching."); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e2.svc.AnswerDecisionAs(ctx, decider, e2.task.ID, d2.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("after a newer turn: %v", err)
	}
	if got, _ := e2.store.Decision(ctx, d2.ID); got.State != domain.DecisionCancelled {
		t.Fatalf("state %s", got.State)
	}

	// The task left planning.
	e3, _, run3 := planDecisionEnv(t)
	if err := e3.complete(t, run3, offered); err != nil {
		t.Fatal(err)
	}
	d3 := openOne(t, e3)
	if _, err := e3.svc.CancelTask(ctx, e3.task.ID, "no"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e3.svc.AnswerDecisionAs(ctx, decider, e3.task.ID, d3.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("after the task left planning: %v", err)
	}

	// Past its time to live.
	e4, _, run4 := planDecisionEnv(t)
	if err := e4.complete(t, run4, offered); err != nil {
		t.Fatal(err)
	}
	d4 := openOne(t, e4)
	e4.clock.now = e4.clock.now.Add(domain.DefaultDecisionTTL + time.Minute)
	if _, _, err := e4.svc.AnswerDecisionAs(ctx, decider, e4.task.ID, d4.ID, "files"); !errors.Is(err, domain.ErrDecisionClosed) {
		t.Fatalf("after the TTL: %v", err)
	}
	if got, _ := e4.store.Decision(ctx, d4.ID); got.State != domain.DecisionExpired {
		t.Fatalf("state %s", got.State)
	}
}

func TestPlanningDecision_ReplacedByNextOffer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	first := openOne(t, e)
	// A new turn is asked and answers with other options.
	m2, run2 := e.ask(t, "And the cache?")
	if err := e.complete(t, run2, strings.Replace(offered, "Which store?", "Which cache?", 1)); err != nil {
		t.Fatal(err)
	}
	_ = m2
	open := openPlanDecisions(t, e)
	if len(open) != 1 || open[0].Request.Question != "Which cache?" {
		t.Fatalf("open %+v", open)
	}
	if got, _ := e.store.Decision(ctx, first.ID); got.State != domain.DecisionCancelled {
		t.Fatalf("first %s", got.State)
	}
}

// KIN-518 review: an answer to the planner's own question does not count toward the task's message cap.
func TestPlanningDecision_AnswerIgnoresMessageCountCap(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	lim := domain.DefaultDiscussionLimits()
	lim.MaxMessagesPerPlan = 1 // the owner's question used it up
	e.svc.Discussion = limitedDiscussion{e.disc, lim}
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	d := openOne(t, e)
	if _, changed, err := e.svc.AnswerDecisionAs(t.Context(), decider, e.task.ID, d.ID, "files"); err != nil || !changed {
		t.Fatalf("answer at the cap: %v %v", changed, err)
	}
}

// The hourly limit still applies: the answer is refused as a limit and the decision stays open.
func TestPlanningDecision_HourlyLimitKeepsTheDecisionOpen(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	lim := domain.DefaultDiscussionLimits()
	lim.MaxMessagesPerHour = 1
	e.svc.Discussion = limitedDiscussion{e.disc, lim}
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	d := openOne(t, e)
	_, _, err := e.svc.AnswerDecisionAs(t.Context(), decider, e.task.ID, d.ID, "files")
	var le *domain.LimitError
	if !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("err %v", err)
	}
	if got, _ := e.store.Decision(t.Context(), d.ID); got.State != domain.DecisionOpen {
		t.Fatalf("state %s", got.State)
	}
}

// limitedDiscussion is memDiscussion with other limits and one send in the last hour.
type limitedDiscussion struct {
	*memDiscussion
	lim domain.DiscussionLimits
}

func (l limitedDiscussion) DiscussionLimits(context.Context) (domain.DiscussionLimits, error) {
	return l.lim, nil
}
func (l limitedDiscussion) UserTurnTimes(context.Context, string, time.Time) ([]time.Time, error) {
	return []time.Time{t0}, nil
}

// Without a decision store the options stay in the answer text (nothing else shows them) and a notice says why.
func TestCompleteDiscussion_WithoutDecisionStoreKeepsTheBlock(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	e.svc.Decisions = nil
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	ms, _ := e.disc.Messages(t.Context(), e.task.ID, "", 100)
	found := false
	for _, m := range ms {
		found = found || m.Role == domain.RoleAssistant && strings.Contains(m.Text, "```decision")
	}
	if !found || e.disc.notices(e.task.ID, domain.NoticeOptionsRejected) != 1 {
		t.Fatalf("block kept=%v", found)
	}
}

// A second offer of the same run under another fence replaces the first instead of failing the completion.
func TestPlanningDecision_SameRunNewFenceReplaces(t *testing.T) {
	t.Parallel()
	e, _, run := planDecisionEnv(t)
	if err := e.complete(t, run, offered); err != nil {
		t.Fatal(err)
	}
	first := openOne(t, e)
	run.Fence++
	req, _, _ := domain.DiscussionOptions(offered)
	if err := e.svc.planningDecisionAsked(t.Context(), e.task, &run, req, t0); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.store.Decision(t.Context(), first.ID); got.State != domain.DecisionCancelled || openOne(t, e).ID == first.ID {
		t.Fatalf("first %s", got.State)
	}
}
