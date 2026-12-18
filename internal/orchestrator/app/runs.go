package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// The orchestrator's run loop (KIN-539, KB KIN-A-14). A chat message starts a read-only CLI run on a runner of the
// project (Placer); the run answers with one JSON object, and Runs applies it: the reply becomes an assistant message and
// every action goes through Service.Submit — the allowlist, the project check and the audit — under the principal who
// wrote the message (their rights, checked again at that moment), never under anything the model wrote. Messages that
// arrive while a run is active wait and are answered by the next run, which resumes the CLI's session. Run state is in
// memory: a lost run leaves its messages unanswered and the next message starts again.

// Timing of the loop.
const (
	// WaitLimit is how long a run waits for a runner before it fails and says so in the chat.
	WaitLimit = 5 * time.Minute
	// Grace is added to the runner's time limit before the Control Plane gives up on a silent run.
	Grace = time.Minute
)

// Placer sends a run to a runner of the project. The adapter runs it read-only (the chat role) whatever the prompt says.
type Placer interface {
	// Place returns ok false (nothing sent) when no runner can take the run now.
	Place(ctx context.Context, r PlaceRequest) (Placement, bool, error)
	Cancel(ctx context.Context, runnerID, stepID string, fence int64, reason string) error
}

// PlaceRequest is a run to send. Session is the CLI session of the previous run: it is continued only on the runner and
// CLI that held it.
type PlaceRequest struct {
	ProjectID string
	StepID    string
	Fence     int64
	Prompt    string
	Session   SessionRef
}

// SessionRef names a CLI session and where it lives.
type SessionRef struct{ ID, RunnerID, Agent string }

// Placement says where the run went and how long it may take.
type Placement struct {
	RunnerID string
	Agent    string
	Timeout  time.Duration
}

// Briefer lists the project's tasks the model may name (untrusted titles; the caller bounds them).
type Briefer interface {
	Tasks(ctx context.Context, projectID string) ([]domain.TaskLine, error)
}

// ToolSource reads the run's tool calls the reader has not seen (KIN-540). Calls is the adapter's JSON-ready view.
type ToolSource interface {
	Tools(ctx context.Context, stepID string, fence, cursor int64, running bool) (ToolsPage, error)
}

// ToolsPage is a slice of a run's tool calls: Next is the cursor to ask on with, Capped says more is waiting.
type ToolsPage struct {
	Calls  any
	Next   int64
	Capped bool
}

// Runs drives the orchestrator's runs of every project.
type Runs struct {
	Svc      *Service
	Placer   Placer
	Brief    Briefer
	Tools    ToolSource // optional
	Logger   *slog.Logger
	NewFence func() int64

	mu       sync.Mutex
	projects map[string]*projectState
}

type projectState struct {
	run       *domain.Run
	actor     auth.Principal // who the next run acts for: the newest message's author, authenticated by the request
	covered   int64          // messages up to this Seq are answered (0: not known yet)
	session   SessionRef
	again     bool   // messages arrived while the run was active
	prompt    string // of the waiting run
	messageID string // the newest message the run answers
	since     time.Time
	deadline  time.Time
	// last is the run shown by the live view after it ended.
	last *domain.Run
}

func (r *Runs) state(projectID string) *projectState {
	if r.projects == nil {
		r.projects = map[string]*projectState{}
	}
	st := r.projects[projectID]
	if st == nil {
		st = &projectState{}
		r.projects[projectID] = st
	}
	return st
}

func (r *Runs) log() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}

// Kick tells the loop that p wrote to the project's chat: it starts a run, or queues the message for the active one.
// p comes from the authenticated request; its rights on the project are checked here and again at every action.
func (r *Runs) Kick(ctx context.Context, p auth.Principal, projectID string) error {
	if err := r.Svc.authorize(ctx, p, projectID); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.state(projectID)
	st.actor = p
	if st.run != nil {
		st.again = true
		return nil
	}
	return r.start(ctx, projectID, st)
}

// start builds the prompt from the unanswered messages and places the run. The caller holds r.mu.
func (r *Runs) start(ctx context.Context, projectID string, st *projectState) error {
	msgs, err := r.Svc.Repo.Messages(ctx, projectID, 0, domain.MaxHistory+50)
	if err != nil {
		return err
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 { // oldest first
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	if st.covered == 0 { // after a restart: what the last reply followed was answered
		for _, m := range msgs {
			if m.Role == domain.RoleAssistant {
				st.covered = m.Seq
			}
		}
	}
	var pending, history []domain.Message
	for _, m := range msgs {
		m.Text = redact.Lines(m.Text)
		switch {
		case m.Seq > st.covered && m.Role == domain.RoleUser:
			pending = append(pending, m)
		case m.Seq <= st.covered || m.Role != domain.RoleUser:
			history = append(history, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	history = history[max(len(history)-domain.MaxHistory, 0):]
	tasks, err := r.Brief.Tasks(ctx, projectID)
	if err != nil {
		return err
	}
	for i := range tasks {
		tasks[i].Title = redact.Text(tasks[i].Title)
	}
	run := &domain.Run{ID: r.Svc.NewID(), ProjectID: projectID, Fence: r.fence(), State: domain.RunWaiting,
		Covers: pending[len(pending)-1].Seq}
	prompt := domain.Prompt(domain.PromptInput{Tasks: tasks, History: history, Pending: pending, Resumed: st.session.ID != ""})
	st.run, st.again, st.since = run, false, r.Svc.Now()
	st.pending(prompt, pending[len(pending)-1].ID)
	return r.place(ctx, st)
}

// pending remembers what a waiting run needs to be placed again.
func (st *projectState) pending(prompt, messageID string) {
	st.prompt, st.messageID = prompt, messageID
}

func (r *Runs) fence() int64 {
	if r.NewFence != nil {
		return r.NewFence()
	}
	return r.Svc.Now().UnixNano()
}

// place sends the waiting run. The caller holds r.mu.
func (r *Runs) place(ctx context.Context, st *projectState) error {
	run := st.run
	pl, ok, err := r.Placer.Place(ctx, PlaceRequest{ProjectID: run.ProjectID, StepID: run.StepID(), Fence: run.Fence,
		Prompt: st.prompt, Session: st.session})
	if err != nil {
		return fmt.Errorf("placing the orchestrator run: %w", err)
	}
	if !ok {
		return nil // stays waiting; Tick tries again
	}
	run.State, run.RunnerID, run.Agent = domain.RunRunning, pl.RunnerID, pl.Agent
	st.deadline = r.Svc.Now().Add(pl.Timeout + Grace)
	return nil
}

// Tick places waiting runs, ends the ones past their time and is called every few seconds.
func (r *Runs) Tick(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.Svc.Now()
	for pid, st := range r.projects {
		run := st.run
		if run == nil {
			continue
		}
		switch {
		case run.State == domain.RunWaiting && now.Sub(st.since) > WaitLimit:
			r.finish(ctx, pid, st, "no runner could take the request in time")
		case run.State == domain.RunWaiting:
			if err := r.place(ctx, st); err != nil {
				r.log().Warn("orchestrator run not placed", "project", pid, "err", err)
			}
		case run.State == domain.RunRunning && now.After(st.deadline):
			_ = r.Placer.Cancel(ctx, run.RunnerID, run.StepID(), run.Fence, "timeout")
			r.finish(ctx, pid, st, "no answer in time")
		}
	}
}

// finish ends the run as failed and tells the chat. The caller holds r.mu.
func (r *Runs) finish(ctx context.Context, projectID string, st *projectState, why string) {
	run := st.run
	run.State = domain.RunFailed
	st.run, st.last, st.again = nil, run, false
	if _, err := r.Svc.AddAssistantMessage(ctx, projectID, "The orchestrator could not answer: "+oneLine(why)+". Send your message again."); err != nil {
		r.log().Warn("orchestrator failure not posted", "project", projectID, "err", err)
	}
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(redact.Text(s)), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.ToValidUTF8(s, "")
}

// current returns the project's state when step, runner and fence name its running run. The caller holds r.mu.
func (r *Runs) current(step, runnerID string, fence int64) (string, *projectState, error) {
	id, ok := domain.RunIDOf(step)
	if !ok {
		return "", nil, domain.ErrStaleRun
	}
	for pid, st := range r.projects {
		if run := st.run; run != nil && run.ID == id {
			if run.State != domain.RunRunning || run.RunnerID != runnerID || run.Fence != fence {
				return "", nil, domain.ErrStaleRun
			}
			return pid, st, nil
		}
	}
	return "", nil, domain.ErrStaleRun
}

// Check verifies that the runner's event is about the current run (any event of it).
func (r *Runs) Check(step, runnerID string, fence int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _, err := r.current(step, runnerID, fence)
	return err
}

// Fail ends the run the runner could not answer.
func (r *Runs) Fail(ctx context.Context, step, runnerID string, fence int64, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, st, err := r.current(step, runnerID, fence)
	if err != nil {
		return err
	}
	r.finish(ctx, pid, st, reason)
	return nil
}

// ChangedFiles stops a run whose CLI changed files: it must only read.
func (r *Runs) ChangedFiles(ctx context.Context, step, runnerID string, fence int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, st, err := r.current(step, runnerID, fence)
	if err != nil {
		return err
	}
	_ = r.Placer.Cancel(ctx, runnerID, step, fence, "read-only")
	r.finish(ctx, pid, st, "the run changed files, which it may not")
	return nil
}

// Complete applies the run's answer, only while the run is RUNNING under this runner and fence. The output and the
// session id are the runner's untrusted report.
func (r *Runs) Complete(ctx context.Context, step, runnerID string, fence int64, output, session string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	pid, st, err := r.current(step, runnerID, fence)
	if err != nil {
		return err
	}
	run := st.run
	actor, messageID := st.actor, st.messageID
	reply := domain.ParseReply(output)
	text := redact.Lines(reply.Text)
	if text == "" {
		text = "Done."
	}
	if reply.Dropped > 0 {
		text += fmt.Sprintf("\n\n(%d more actions were dropped: at most %d per answer.)", reply.Dropped, domain.MaxActionsPerRun)
	}
	// Mark the run over first: a failure below must not run the same actions twice.
	run.State = domain.RunAnswered
	st.run, st.last = nil, run
	st.covered = run.Covers
	if session != "" {
		st.session = SessionRef{ID: session, RunnerID: run.RunnerID, Agent: run.Agent}
	}
	if _, err := r.Svc.AddAssistantMessage(ctx, pid, text); err != nil {
		return fmt.Errorf("storing the reply: %w", err)
	}
	for _, raw := range reply.Actions {
		rec, err := r.Svc.Submit(ctx, actor, pid, messageID, raw)
		if errors.Is(err, domain.ErrNotFound) {
			// The author lost the right to use the project: audited by Submit, nothing stored; the rest is not tried.
			r.log().Warn("orchestrator actions refused: caller may not use the project", "project", pid)
			break
		}
		if err != nil {
			r.log().Warn("orchestrator action not decided", "project", pid, "type", rec.Type, "err", err)
		}
	}
	if st.again {
		st.again = false
		if err := r.start(ctx, pid, st); err != nil {
			r.log().Warn("orchestrator next run not started", "project", pid, "err", err)
		}
	}
	return nil
}

// Live is what a reader of the project's chat sees of the current (or latest) run.
type Live struct {
	RunID   string
	State   domain.RunState // "" when the project has no run in memory
	Running bool
	Tools   ToolsPage
}

// Live returns the run's state and its tool calls after the cursor, for anyone who may use the project.
func (r *Runs) Live(ctx context.Context, p auth.Principal, projectID string, cursor int64) (Live, error) {
	if err := r.Svc.authorize(ctx, p, projectID); err != nil {
		return Live{}, err
	}
	r.mu.Lock()
	var run domain.Run
	if st := r.projects[projectID]; st != nil {
		switch {
		case st.run != nil:
			run = *st.run
		case st.last != nil:
			run = *st.last
		}
	}
	r.mu.Unlock()
	if run.ID == "" {
		return Live{}, nil
	}
	out := Live{RunID: run.ID, State: run.State, Running: run.State == domain.RunRunning}
	out.Tools.Next = cursor
	if r.Tools != nil && run.State != domain.RunWaiting {
		page, err := r.Tools.Tools(ctx, run.StepID(), run.Fence, cursor, out.Running)
		if err != nil {
			return Live{}, err
		}
		out.Tools = page
	}
	return out, nil
}
