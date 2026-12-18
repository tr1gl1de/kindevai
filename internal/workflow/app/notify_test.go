package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeNotifier struct {
	mu       sync.Mutex
	finished []string // id:state of completed/failed/merged events
	events   []TaskEvent
	fail     error
}

func (f *fakeNotifier) TaskEvent(_ context.Context, t domain.Task, e TaskEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.events = append(f.events, e)
	if e.Kind == EventCompleted || e.Kind == EventFailed || e.Kind == EventMerged {
		f.finished = append(f.finished, t.ID+":"+string(t.State))
	}
	return nil
}

func (f *fakeNotifier) kinds() []TaskEventKind {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []TaskEventKind
	for _, e := range f.events {
		out = append(out, e.Kind)
	}
	return out
}

func (f *fakeNotifier) of(k TaskEventKind) []TaskEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []TaskEvent
	for _, e := range f.events {
		if e.Kind == k {
			out = append(out, e)
		}
	}
	return out
}

// failTask runs the task's first step into a final failure (all attempts fail).
func (e env) failTask(t *testing.T, task domain.Task) error {
	t.Helper()
	ctx := t.Context()
	ex, err := e.svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := ex.StepByKey("backend").ID
	var last error
	for range DefaultMaxAttempts {
		lease, err := e.svc.Claim(ctx, id, "r1")
		if err != nil {
			t.Fatal(err)
		}
		_ = e.svc.StartStep(ctx, id, "r1", lease.Fence)
		last = e.svc.FailStep(ctx, id, "r1", lease.Fence, "exit 1")
	}
	return last
}

func TestFailedTaskNotifiesOnce(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.readyTask(t)
	if err := e.failTask(t, task); err != nil {
		t.Fatal(err)
	}
	if len(n.finished) != 1 || n.finished[0] != task.ID+":FAILED" {
		t.Fatalf("finished = %v", n.finished)
	}
}

func TestCompletedTaskNotifiesButOtherTransitionsDoNot(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.readyTask(t)
	ctx := t.Context()
	if _, err := e.svc.BlockTask(ctx, task.ID, domain.WaitRunner, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ResumeTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if len(n.finished) != 0 {
		t.Fatalf("finished after block/resume = %v", n.finished)
	}
	// KIN-144: entering BLOCKED is its own event, with the reason category only.
	if b := n.of(EventBlocked); len(b) != 1 || b[0].Reason != "runner" || b[0].Seq == "" {
		t.Fatalf("blocked events = %+v", b)
	}
	// VERIFYING -> COMPLETED goes through updateTask, the path every task use case shares.
	for _, to := range []domain.TaskState{domain.TaskRunning, domain.TaskVerifying, domain.TaskCompleted} {
		if _, err := e.svc.updateTask(ctx, task.ID, func(_ context.Context, tk *domain.Task, now time.Time) error {
			return tk.Transition(to, domain.Reason{}, now)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if len(n.finished) != 1 || n.finished[0] != task.ID+":COMPLETED" {
		t.Fatalf("finished = %v", n.finished)
	}
}

func TestCancelledTaskDoesNotNotify(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.readyTask(t)
	if _, err := e.svc.CancelTask(t.Context(), task.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	if len(n.finished) != 0 {
		t.Fatalf("finished = %v", n.finished)
	}
}

func TestNotifierFailureFailsTheTransition(t *testing.T) {
	t.Parallel()
	e := newEnv()
	boom := errors.New("outbox down")
	e.svc.Notifier = &fakeNotifier{fail: boom}
	task := e.readyTask(t)
	if err := e.failTask(t, task); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the notifier's error", err)
	}
}

// KIN-144 AC: a plan revision that waits for review is announced once per revision (entering AWAITING_APPROVAL).
func TestAwaitingApprovalIsAnnouncedPerRevision(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.analyzingTask(t)
	e.policy.raise = domain.RiskL3
	if _, err := e.svc.SubmitPlan(t.Context(), task.ID, plan(domain.RiskL0), "planner"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SubmitPlan(t.Context(), task.ID, plan(domain.RiskL0), "planner"); err != nil {
		t.Fatal(err)
	}
	evs := n.of(EventAwaitingApproval)
	if len(evs) != 2 || evs[0].Revision != 1 || evs[1].Revision != 2 || evs[0].Seq == evs[1].Seq {
		t.Fatalf("awaiting approval events = %+v (all %v)", evs, n.kinds())
	}
}

// KIN-144: the artifact upload announces the count and at most MaxArtifactNames names; KIN-134: and the artifact
// ids, so the Telegram bot can send the files themselves.
func TestArtifactsReturnedAnnouncesNamesOnly(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.readyTask(t)
	names := make([]string, MaxArtifactNames+5)
	ids := make([]string, len(names))
	for i := range names {
		names[i], ids[i] = "f.txt", "A"+strconv.Itoa(i)
	}
	if err := e.svc.ArtifactsReturned(t.Context(), task.ID, "att1", names, ids); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ArtifactsReturned(t.Context(), task.ID, "att2", nil, nil); err != nil {
		t.Fatal(err)
	}
	a := n.of(EventArtifacts)
	if len(a) != 1 || a[0].Count != len(names) || len(a[0].Names) != MaxArtifactNames || a[0].Seq != "att1" ||
		!slices.Equal(a[0].Artifacts, ids[:MaxArtifactNames]) {
		t.Fatalf("artifact events = %+v", a)
	}
}

func TestViewersExpire(t *testing.T) {
	t.Parallel()
	var v *Viewers
	v.Seen("u", "t", time.Now()) // nil: no-op
	if v.Present("u", "t", time.Now()) {
		t.Fatal("nil viewers present")
	}
	v = &Viewers{}
	t0 := time.Now()
	v.Seen("u", "t", t0)
	if !v.Present("u", "t", t0.Add(ViewerTTL)) || v.Present("u", "t", t0.Add(ViewerTTL+time.Second)) || v.Present("x", "t", t0) {
		t.Fatal("presence window")
	}
}

// KIN-390: the message about a finished task carries the agent's summary for the person.
func TestCompletedTaskEventCarriesTheSummary(t *testing.T) {
	t.Parallel()
	e := newEnv()
	n := &fakeNotifier{}
	e.svc.Notifier = n
	task := e.readyTask(t)
	ctx := t.Context()
	ex, err := e.svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := ex.StepByKey("backend").ID
	lease, err := e.svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.StartStep(ctx, id, "r1", lease.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAgentReport(ctx, id, "r1", lease.Fence,
		domain.AgentReport{Result: `{"summary":"x","report":"Вход теперь проверяет почту."}`}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompleteStep(ctx, id, "r1", lease.Fence); err != nil {
		t.Fatal(err)
	}
	for _, to := range []domain.TaskState{domain.TaskVerifying, domain.TaskCompleted} {
		if _, err := e.svc.updateTask(ctx, task.ID, func(_ context.Context, tk *domain.Task, now time.Time) error {
			if tk.State == to {
				return nil
			}
			return tk.Transition(to, domain.Reason{}, now)
		}); err != nil {
			t.Fatal(err)
		}
	}
	got := n.of(EventCompleted)
	if len(got) != 1 || got[0].Summary != "Вход теперь проверяет почту." {
		t.Fatalf("completed events = %+v", got)
	}
}

// fakeChat records the finish summaries posted to the project chat (KIN-541), idempotent on task/kind/seq like the
// contract demands; fail makes every post fail.
type fakeChat struct {
	mu    sync.Mutex
	posts []FinishNote
	seen  map[string]bool
	fail  error
}

func (f *fakeChat) PostFinish(_ context.Context, t domain.Task, n FinishNote) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	key := "task/" + t.ID + "/" + string(n.Kind) + "/" + n.Seq
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	if f.seen[key] {
		return nil
	}
	f.seen[key] = true
	f.posts = append(f.posts, n)
	return nil
}

func (f *fakeChat) kinds() []TaskEventKind {
	var out []TaskEventKind
	for _, p := range f.posts {
		out = append(out, p.Kind)
	}
	return out
}

// KIN-541: the project chat gets one summary per finishing event (review, merged), with the pull request's number,
// next to the Telegram notification.
func TestFinishSummaryIsPostedToTheProjectChat(t *testing.T) {
	t.Parallel()
	e := newCIEnv()
	n, chat := &fakeNotifier{}, &fakeChat{}
	e.svc.Notifier, e.svc.Chat = n, chat
	task, a := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.ciEvent(t, a, "d1")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task = %s", tk.State)
	}
	if !slices.Equal(chat.kinds(), []TaskEventKind{EventPROpened, EventMerged}) {
		t.Fatalf("chat posts = %v, want review then merged", chat.kinds())
	}
	m := n.of(EventMerged)
	if len(m) != 1 || m[0].PullRequest != a.PRNumber || a.PRNumber == 0 || chat.posts[1].PullRequest != a.PRNumber ||
		chat.posts[1].Seq != m[0].Seq {
		t.Fatalf("merged event = %+v, chat %+v, want pull request %d", m, chat.posts, a.PRNumber)
	}
	// A replayed announcement (same keys) posts nothing more.
	tk, _ := e.state(t, task.ID)
	for _, p := range chat.posts {
		_ = chat.PostFinish(context.Background(), tk, p)
	}
	if len(chat.posts) != 2 {
		t.Fatalf("replay posted again: %v", chat.kinds())
	}
}

// Review of KIN-541: which events post, with or without a Telegram notifier, and a failing chat never blocks.
func TestFinishPostsOnlyFinishingEvents(t *testing.T) {
	t.Parallel()
	task := domain.Task{ID: "t1"}
	cases := []struct {
		kind TaskEventKind
		post bool
	}{
		{EventFailed, true}, {EventCompleted, true}, {EventMerged, true}, {EventPROpened, true},
		{EventBlocked, false}, {EventAwaitingApproval, false}, {EventDecision, false}, {EventPlanAnswer, false},
	}
	for _, c := range cases {
		chat := &fakeChat{}
		s := &Service{Chat: chat} // no Notifier
		if err := s.notify(context.Background(), task, TaskEvent{Kind: c.kind, Seq: "1", Summary: "done"}); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		if got := len(chat.posts) == 1; got != c.post {
			t.Errorf("%s: posted = %v, want %v", c.kind, got, c.post)
		}
	}
}

func TestAFailingChatNeverBlocksTheNotice(t *testing.T) {
	t.Parallel()
	n, chat := &fakeNotifier{}, &fakeChat{fail: errors.New("chat store down")}
	s := &Service{Chat: chat, Notifier: n}
	if err := s.notify(context.Background(), domain.Task{ID: "t1"}, TaskEvent{Kind: EventMerged, Seq: "1"}); err != nil {
		t.Fatalf("a chat error leaked: %v", err)
	}
	if len(n.of(EventMerged)) != 1 {
		t.Fatalf("the Telegram notice was lost: %v", n.kinds())
	}
}
