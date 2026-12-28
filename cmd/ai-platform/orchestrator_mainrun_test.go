package main

import (
	"context"
	"crypto/rand"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-653: the main chat's run is really placed on a runner. Its assignment passes the check the runner applies, and
// nothing of a project reaches a runner that may not serve it.

// grantPool offers each runner only for the projects it was granted.
type grantPool struct {
	mu     sync.Mutex
	grants map[string][]string // runner id -> project ids
	old    bool                // the runners' agents predate chat runs
}

func (p *grantPool) set(grants map[string][]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.grants = grants
}

func (p *grantPool) Candidates(_ context.Context, projectID string) ([]workflowapp.Candidate, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []workflowapp.Candidate
	for id, projects := range p.grants {
		if slices.Contains(projects, projectID) {
			out = append(out, workflowapp.Candidate{ID: id, Tools: []string{"claude", "codex"}, DiskHeavyAllowed: true, Chats: !p.old})
		}
	}
	return out, nil
}

type mainEnv struct {
	chatEnv
	pool   *grantPool
	r1, r2 string
	mu     *sync.Mutex
	at     *time.Time
}

func newMainEnv(t *testing.T) mainEnv {
	t.Helper()
	e := newAcceptanceEnv(t, 0)
	for _, id := range []string{e.runnerID, e.other} {
		advertise(t, e.cp, id, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	}
	pool := &grantPool{}
	e.cp.wf.Runners = pool
	logger := slog.New(slog.DiscardHandler)
	_, svc := newOrchestrator(e.cp.inst.DB, e.trk.Projects.svc, newAudit(e.cp.inst, logger), logger)
	mu, at := &sync.Mutex{}, new(time.Time)
	*at = time.Now()
	svc.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return *at }
	svc.Executor, svc.NewID = orchestratorExecutor{e.cp.wf}, rand.Text
	runs := &orchapp.Runs{Svc: svc, Placer: orchestratorPlacer{e.cp.wf}, Brief: orchestratorBrief{e.cp.inst.DB, e.cp.wf}}
	wireOrchestratorTracker(runs, svc, e.trk, e.integ)
	c := mainEnv{chatEnv: chatEnv{e: e, svc: svc, runs: runs}, pool: pool, r1: e.runnerID, r2: e.other, mu: mu, at: at}
	return c
}

func (c mainEnv) later(d time.Duration) {
	c.mu.Lock()
	*c.at = c.at.Add(d)
	c.mu.Unlock()
}

func (c mainEnv) say(t *testing.T, words string) orchdomain.Message {
	t.Helper()
	chat := orchdomain.MainChat(ownerP.UserID)
	m, err := c.svc.PostMessage(t.Context(), ownerP, chat, words)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.runs.Kick(t.Context(), ownerP, chat); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	return m
}

func (c mainEnv) tick(t *testing.T) {
	t.Helper()
	c.runs.Tick(t.Context())
	c.runs.Wait()
}

// sent is the newest assignment to the runner, after the runner's own check.
func (c mainEnv) sent(t *testing.T, runnerID string, n int) protocol.Assign {
	t.Helper()
	got := chatAssigns(t, c.e.cp, runnerID)
	if len(got) != n {
		t.Fatalf("%d assignments to %s, want %d", len(got), runnerID, n)
	}
	a := got[n-1]
	as := sessionapp.AssignmentOf(a)
	if err := sessiondomain.CheckAssignment(as, sessiondomain.Policy{Projects: []string{a.Project}}); err != nil {
		t.Fatalf("the runner refuses %+v: %v", a, err)
	}
	if !as.ReadOnly() || !as.Chat() || a.Repository != noRepository || a.Base != "" || a.Credential != nil || len(a.Scope) != 0 ||
		a.BypassPermissions || a.Task != protocol.MainChatTask(ownerP.UserID) {
		t.Fatalf("assign %+v", a)
	}
	return a
}

func (c mainEnv) answer(t *testing.T, runnerID string, a protocol.Assign, output string) {
	t.Helper()
	if err := c.runs.Complete(t.Context(), a.Step, runnerID, a.Fence, output, "sess-1"); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
}

func (c mainEnv) texts(t *testing.T) []orchdomain.Message {
	t.Helper()
	list, _, err := c.svc.Messages(t.Context(), ownerP, orchdomain.MainChat(ownerP.UserID), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(list)
	return list
}

func (c mainEnv) live(t *testing.T) orchapp.Live {
	t.Helper()
	l, err := c.runs.Live(t.Context(), ownerP, orchdomain.MainChat(ownerP.UserID), orchapp.LiveCursors{})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (c mainEnv) tracker(t *testing.T) (alpha, beta string) {
	t.Helper()
	w := c.e.trk.TaskReads.Writes
	a, err := w.Create(t.Context(), ownerP, "p1", "Fix the shopping cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Create(t.Context(), ownerP, "p2", "Repair the login form", "The button does nothing.", "")
	if err != nil {
		t.Fatal(err)
	}
	return a.Key, b.Key
}

func TestMainChatRunGoesToTheRunnerThatServesEveryProject(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	alpha, beta := c.tracker(t)
	c.pool.set(map[string][]string{c.r1: {"p1"}, c.r2: {"p1", "p2"}})

	c.say(t, "what is in "+alpha+" and "+beta)
	a := c.sent(t, c.r2, 1)
	for _, want := range []string{"project=p1 name=Alpha", "project=p2 name=Beta", "Totals are wrong.", "The button does nothing."} {
		if !strings.Contains(a.Prompt, want) {
			t.Fatal(want, a.Prompt)
		}
	}
	if a.Resume != "" || len(chatAssigns(t, c.e.cp, c.r1)) != 0 {
		t.Fatalf("assign %+v", a)
	}
	c.answer(t, c.r2, a, `{"reply":"Both are broken.","actions":[]}`)
	if got := c.texts(t); got[len(got)-1].Text != "Both are broken." || len(c.live(t).Uncovered) != 0 {
		t.Fatalf("%+v", got)
	}
	if kinds := c.e.cp.auditKinds(t); !strings.Contains(kinds, orchapp.KindRunPlaced) {
		t.Fatal(kinds)
	}

	// The next message continues the CLI session on the same runner for the same projects.
	c.say(t, "and now?")
	a = c.sent(t, c.r2, 2)
	if a.Resume != "sess-1" {
		t.Fatalf("resume %q", a.Resume)
	}
}

func TestMainChatNarrowsToWhatOneRunnerMayBeTold(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	alpha, beta := c.tracker(t)
	c.pool.set(map[string][]string{c.r1: {"p1", "p2"}})
	c.say(t, "what is in "+beta)
	a := c.sent(t, c.r1, 1)
	c.answer(t, c.r1, a, `{"reply":"In Beta the button does nothing.","actions":[]}`)

	// The runner loses Beta: nothing of it, its name and the answer written from it included, goes there again.
	c.pool.set(map[string][]string{c.r1: {"p1"}})
	c.say(t, "что по "+alpha+"?")
	a = c.sent(t, c.r1, 2)
	for _, not := range []string{"name=Beta", "project=p2", "the button does nothing", "The button does nothing.", "Repair the login form"} {
		if strings.Contains(strings.SplitN(a.Prompt, "## The owner's new messages", 2)[0], not) {
			t.Fatal("told of an uncovered project: ", not, a.Prompt)
		}
	}
	if a.Resume != "" || !strings.Contains(a.Prompt, "Totals are wrong.") {
		t.Fatalf("resume %q", a.Resume)
	}
	c.answer(t, c.r1, a, `{"reply":"Totals.","actions":[]}`)
	got := c.texts(t)
	if line := got[len(got)-1].Text; line != "В этот ответ не вошли проекты: Beta (нет машины в сети)." {
		t.Fatal(line)
	}
	// KIN-698: the platform's own line carries a code, so the chat shows its project names as plain text.
	if code := got[len(got)-1].Notice.Code; code != orchdomain.NoticeUncovered {
		t.Fatalf("code %q", code)
	}
	l := c.live(t)
	if len(l.Uncovered) != 1 || l.Uncovered[0].ProjectID != "p2" || l.Uncovered[0].Name != "Beta" || l.Uncovered[0].Reason != orchdomain.UncoveredNoRunner {
		t.Fatalf("live %+v", l)
	}

	// An action named for the uncovered project is refused with its reason, whatever the model guessed.
	m := c.say(t, "create a task in Beta to add refunds")
	a = c.sent(t, c.r1, 3)
	if strings.Contains(a.Prompt, "Not covered") || strings.Contains(a.Prompt, "не вошли проекты") || strings.Contains(a.Prompt, "name=Beta") {
		t.Fatal(a.Prompt)
	}
	c.answer(t, c.r1, a, `{"reply":"ok","actions":[{"type":"create_issue","title":"Add refunds","project":"p1"}]}`)
	acts := c.actionsOf(t, ownerP, m.ID)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusRejected || acts[0].Reason != orchdomain.ReasonNotCovered || acts[0].ProjectID != "p2" {
		t.Fatalf("%+v", acts)
	}
	list, err := c.e.trk.TaskReads.List(t.Context(), ownerP, "p2", integrationsapp.TaskQuery{})
	if err != nil || len(list.Tasks) != 1 {
		t.Fatalf("%+v %v", list, err)
	}

	// No project named: only the covered one is offered or acted in.
	m = c.say(t, "create a task add export")
	a = c.sent(t, c.r1, 4)
	c.answer(t, c.r1, a, `{"reply":"ok","actions":[{"type":"create_issue","title":"Add export"}]}`)
	for _, act := range c.actionsOf(t, ownerP, m.ID) {
		if act.ProjectID != "p1" {
			t.Fatalf("%+v", act)
		}
	}
}

func TestMainChatWithoutAMachineSaysSoAndAnswersWhenOneAppears(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	c.pool.set(nil)
	m := c.say(t, "what is left?")
	got := c.texts(t)
	last := got[len(got)-1]
	if len(got) != 2 || last.Notice.Code != orchdomain.NoticeRunFailed || last.Notice.Params.Reason != orchdomain.FailNoRunner {
		t.Fatalf("told at once: %+v", got)
	}
	// It keeps waiting, past the limit of an ordinary run, and says nothing more.
	for range 3 {
		c.later(time.Hour)
		c.tick(t)
	}
	if l := c.live(t); l.State != orchdomain.RunWaiting || l.Wait != orchdomain.WaitNoRunner || len(c.texts(t)) != 2 {
		t.Fatalf("live %+v %+v", l, c.texts(t))
	}
	// Another message is answered at once too, and both are taken up when a machine appears.
	c.say(t, "and the cart?")
	if len(c.texts(t)) != 4 {
		t.Fatalf("%+v", c.texts(t))
	}
	id := c.live(t).RunID
	c.later(time.Hour)
	c.pool.set(map[string][]string{c.r1: {"p1", "p2"}})
	c.tick(t)
	a := c.sent(t, c.r1, 1)
	if !strings.Contains(a.Prompt, m.Text) || !strings.Contains(a.Prompt, "and the cart?") || c.live(t).RunID != id {
		t.Fatalf("%s %+v", a.Prompt, c.live(t))
	}
	c.answer(t, c.r1, a, `{"reply":"Nothing.","actions":[]}`)
	if got := c.texts(t); got[len(got)-1].Text != "Nothing." {
		t.Fatalf("%+v", got)
	}
}

func TestMainChatIsNotPlacedOnAnAgentThatPredatesChatRuns(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	c.pool.old = true
	c.pool.set(map[string][]string{c.r1: {"p1", "p2"}})
	c.say(t, "what is left?")
	if len(chatAssigns(t, c.e.cp, c.r1)) != 0 || c.live(t).Wait != orchdomain.WaitNoRunner {
		t.Fatalf("live %+v", c.live(t))
	}
}
