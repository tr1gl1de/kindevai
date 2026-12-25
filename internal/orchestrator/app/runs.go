package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// The orchestrator's run loop (KIN-539, KB KIN-A-14). A chat message starts a read-only CLI run on a runner of the
// project (Placer); the run answers with one JSON object, and Runs applies it: the reply becomes an assistant message and
// every action goes through Service.Submit — the allowlist, the project check and the audit — under the principal who
// wrote the message (their rights, checked again at that moment), never under anything the model wrote. Messages that
// arrive while a run is active wait and are answered by the next run, which resumes the CLI's session. Run state is in
// memory: a lost run leaves its messages unanswered and the next message starts again. Messages whose tries all failed step
// aside for other people's (KIN-607) until their author writes again.

// Timing of the loop.
const (
	// WaitLimit is how long a run waits for a runner before it fails and says so in the chat.
	WaitLimit = 5 * time.Minute
	// Grace is added to the runner's time limit before the Control Plane gives up on a silent run.
	Grace = time.Minute
)

// Limits on what the model's output does on its own (KIN-539). Beyond them an action is held for the owner's tap or refused.
const (
	// MaxDestructivePerRun: cancel_task, interrupt_task and revise_plan that run without a tap, per run.
	MaxDestructivePerRun = 3
	// MaxCreatesPerRun: create_task that run without a tap, per run (per message): pasted text with many "create a task"
	// lines must not fan out (KIN-562).
	MaxCreatesPerRun = 1
	// MaxAutoPerHour: actions that ran on their own in one project in an hour; more are rejected (rate_limited).
	MaxAutoPerHour = 30
	// MaxAttempts: runs for the same messages before the orchestrator stops retrying them on its own.
	MaxAttempts = 3
)

// ActorResolver rebuilds the principal of a user (after a restart nobody's request is at hand). Optional: without one
// only authors seen since the process started can act.
type ActorResolver interface {
	Principal(ctx context.Context, userID string) (auth.Principal, error)
}

// Placer sends a run to a runner of the project. The adapter runs it read-only (the chat role) whatever the prompt says.
type Placer interface {
	// Place returns ok false (nothing sent) when no runner can take the run now; the placement then has only Wait.
	Place(ctx context.Context, r PlaceRequest) (Placement, bool, error)
	Cancel(ctx context.Context, runnerID, stepID string, fence int64, reason string) error
}

// PlaceRequest is a run to send. Session is the CLI session of the previous run: it is continued only on the runner and
// CLI that held it. A run of a main chat (KIN-652) has no ProjectID, no checkout and no Prompt: OwnerID is whose chat it
// is and Projects what it may cover. The placer chooses the runner first and asks Compose for the prompt of the projects
// that runner may be told of (KIN-653).
type PlaceRequest struct {
	ProjectID string
	OwnerID   string
	Projects  []string
	StepID    string
	Fence     int64
	Prompt    string
	Session   SessionRef
	// Compose (a main chat's run) writes the prompt for the target and names the session to continue ("" for a fresh
	// one); ok false: the run is not to be sent after all.
	Compose func(t Target) (prompt, resume string, ok bool)
}

// Target is where a run of a main chat is about to go, and the projects it may be told of.
type Target struct {
	RunnerID, Agent string
	Projects        []string
}

// SessionRef names a CLI session and where it lives.
type SessionRef struct{ ID, RunnerID, Agent string }

// Placement says where the run went and how long it may take.
type Placement struct {
	RunnerID string
	Agent    string
	Timeout  time.Duration
	// Wait is why no runner could take the run.
	Wait domain.WaitReason
	// Uncovered (a main chat's run) are the projects the target may not be told of; Name is filled by the caller.
	Uncovered []domain.Uncovered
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

// Glancer (optional part of a Tracker) reads only the newest tasks of a board, for a run that covers several projects.
type Glancer interface {
	Glance(ctx context.Context, actor auth.Principal, projectID string) (domain.TrackerBoard, error)
}

// Runs drives the orchestrator's runs of every chat: the projects' and people's main chats. Where this file says
// "project" of a state or an id, it means the chat's key.
type Runs struct {
	Svc     *Service
	Placer  Placer
	Brief   Briefer
	Tools   ToolSource    // optional
	Actors  ActorResolver // optional
	Tracker Tracker       // optional: what a run is told of the project's tracker (KIN-650)
	// PanelTools: the panel's tools can be offered to runs (KIN-654, tools.go); the prompt says so.
	PanelTools bool
	Logger     *slog.Logger
	NewFence   func() int64

	// mu guards the projects and every projectState. Whoever needs the database under it takes the transaction first
	// (change): the runner channel reports from inside its own one, which holds the only connection.
	mu       sync.Mutex
	projects map[string]*projectState

	actorsMu sync.Mutex                // a leaf lock: nothing is called under it
	actors   map[string]auth.Principal // authors seen in a request since the start

	wg sync.WaitGroup // the tracker's reads and actions under way
}

type projectState struct {
	run *domain.Run
	// The run answers the messages of ONE author: its actions run under that author's principal and rights, and the
	// owner's words that name a task or ask for one are theirs alone. Others' lines are context text once they are settled,
	// and not in the prompt before.
	author    auth.Principal
	ownerText string              // the author's messages the run answers (untrusted-for-intent checks read this)
	keys      map[string][]string // task id -> the keys the UI shows for it (issue key, local-board key), for "the owner named it"
	messageID string              // the newest message the run answers
	// input is what the prompt is built from; a run that needsRead is sent only once the tracker has been read (reading:
	// that is under way), and board is what was read.
	input     domain.PromptInput
	needsRead bool
	reading   bool
	board     domain.TrackerBoard
	// turn is what the run's tools did and may still do (KIN-654, tools.go); shared by drafts.
	turn *turn
	// scope is what the run covers and, for a main chat, book says which of those projects its actions are meant for.
	// sessionScope is what the CLI session was told of: once one of them leaves the scope, the session is not continued.
	scope        []domain.ProjectRef
	sessionScope []string
	book         domain.ProjectBook
	prompt       string // of the waiting run
	session      SessionRef
	// needsStart: Tick starts a run once none is active. Set when starting one failed (the database did) and when a message
	// arrives during a run; start clears it, as its run takes up every message of its author.
	needsStart bool
	failures   int // runs in a row that ended without an answer, all for author
	// seqs are the messages the run answers. gaveUp holds, by author, the ones no run answered in MaxAttempts, and the ones
	// passed over because their author may not ask: only a newer message of that author takes them up again, even if a reply
	// to someone else has moved the answered position past them. The map is replaced, never changed in place: drafts share it.
	seqs     []int64
	gaveUp   map[string][]int64
	since    time.Time
	deadline time.Time
	// triedAt is when a main chat's run was last offered to the runners.
	triedAt time.Time
	// last is the run shown by the live view after it ended.
	last *domain.Run
	// autoAt is when actions ran on their own in the last hour. Replaced, never changed in place: drafts share it.
	autoAt []time.Time
}

// report applies a runner's report of the running run that step, runner and fence name. The channel calls it inside its
// own transaction, whose commit comes later and may fail (KIN-596). So fn works on a draft of the project's state, which
// replaces the state together with that commit; without it the run is still running and the runner reports again. r.mu is
// not held while fn runs: whatever else changes the state takes the transaction first, but for needsStart, which startLater
// sets when the database cannot be reached. At most one report per transaction: a second one would not see the first
// one's draft.
func (r *Runs) report(ctx context.Context, step, runnerID string, fence int64, fn func(ctx context.Context, projectID string, st *projectState) error) error {
	return r.Svc.Tx.InTx(ctx, func(ctx context.Context) error {
		projectID, draft, err := r.draft(step, runnerID, fence)
		if err != nil {
			return err
		}
		if err := fn(ctx, projectID, draft); err != nil {
			return err
		}
		r.Svc.Tx.AtCommit(ctx, &r.mu, func() {
			st := r.state(projectID)
			// A Kick that failed meanwhile left its mark on the state. Its message was stored before this transaction began,
			// so a run the draft started has taken it into account.
			draft.needsStart = draft.run == nil && (draft.needsStart || st.needsStart)
			*st = *draft
			if st.run != nil && st.needsRead && !st.reading {
				r.spawn(func() { r.prepare(context.Background(), projectID) })
			}
		})
		return nil
	})
}

// draft copies the state of the project whose running run is reported.
func (r *Runs) draft(step, runnerID string, fence int64) (string, *projectState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	projectID, st, err := r.current(step, runnerID, fence)
	if err != nil {
		return "", nil, err
	}
	draft, run := *st, *st.run
	draft.run = &run
	return projectID, &draft, nil
}

// change runs fn, which places or ends runs, in a transaction of its own and under r.mu, always in this order (KIN-576):
// waiting for the connection with r.mu held would deadlock with a runner's report. r.mu is held until the commit, and when
// that or fn fails the project's state is as if nothing had been sent. A run that was there is what it was; one that fn
// prepared stays, waiting: preparing it wrote nothing, and Tick places it. Not for use inside another transaction, whose
// commit comes later: see report.
func (r *Runs) change(ctx context.Context, projectID string, fn func(ctx context.Context, st *projectState) error) error {
	var st *projectState
	var before projectState
	var run domain.Run
	defer func() {
		if st != nil {
			r.mu.Unlock()
		}
	}()
	err := r.Svc.Tx.InTx(ctx, func(ctx context.Context) error {
		r.mu.Lock() // after the transaction began
		st = r.state(projectID)
		if before = *st; st.run != nil {
			run = *st.run
		}
		return fn(ctx, st)
	})
	if err == nil && st != nil && st.run != nil && st.needsRead && !st.reading {
		r.spawn(func() { r.prepare(context.Background(), projectID) })
	}
	if err == nil || st == nil {
		return err
	}
	if before.run != nil {
		*before.run = run
		*st = before
	} else if st.run != nil {
		st.run.State, st.run.RunnerID, st.run.Agent = domain.RunWaiting, "", ""
	}
	if st.run != nil {
		st.run.Wait = "" // not known
	}
	return err
}

// next starts the run of the project's unanswered messages when none is active; when it cannot, Tick tries again.
func (r *Runs) next(ctx context.Context, projectID string) error {
	err := r.change(ctx, projectID, func(ctx context.Context, st *projectState) error {
		if st.run == nil {
			return r.start(ctx, projectID, st)
		}
		return nil
	})
	if err != nil {
		r.startLater(projectID, false)
	}
	return err
}

// startLater has Tick start the project's run; start checks the author's rights itself. An active run is left alone: with
// afterRun Tick starts the next one when it is over, for a message it does not answer, without it nothing is needed.
func (r *Runs) startLater(projectID string, afterRun bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.state(projectID); st.run == nil || afterRun {
		st.needsStart = true
	}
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
// p comes from the authenticated request; its rights on the project are checked here and again at every action. The
// run's actor is never replaced while it is active: a later message waits for the next run.
func (r *Runs) Kick(ctx context.Context, p auth.Principal, projectID string) error {
	// The message is stored: its run starts even if the client is gone (a cancelled request would roll the assignment back).
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := r.Svc.authorize(ctx, p, projectID); err != nil {
		if !errors.Is(err, domain.ErrNotFound) { // not refused, only not known now
			r.startLater(projectID, true)
		}
		return err
	}
	own := false // the run is this message's
	err := r.change(ctx, projectID, func(ctx context.Context, st *projectState) error {
		r.remember(p)
		if run := st.run; run != nil {
			if run.State != domain.RunWaiting || !run.Told {
				st.needsStart = true
				return nil
			}
			own = true
			return r.rebuild(ctx, projectID, st) // nothing was sent: take the new message up now, and say so again
		}
		own, st.failures = true, 0
		return r.start(ctx, projectID, st)
	})
	if err != nil {
		r.startLater(projectID, !own)
	}
	return err
}

// Recover starts the runs of the projects whose chat holds messages no reply answered (after a restart or a crash).
func (r *Runs) Recover(ctx context.Context) error {
	ids, err := r.Svc.Repo.ProjectsWithUnanswered(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, pid := range ids {
		if err := r.next(ctx, pid); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", pid, err))
		}
	}
	return errors.Join(errs...)
}

func (r *Runs) remember(p auth.Principal) {
	r.actorsMu.Lock()
	defer r.actorsMu.Unlock()
	if r.actors == nil {
		r.actors = map[string]auth.Principal{}
	}
	r.actors[p.UserID] = p
}

// actor returns the principal of a message's author; domain.ErrNotFound: there is no such account (any more).
func (r *Runs) actor(ctx context.Context, userID string) (auth.Principal, error) {
	r.actorsMu.Lock()
	p, ok := r.actors[userID]
	r.actorsMu.Unlock()
	if ok {
		return p, nil
	}
	if r.Actors == nil {
		return auth.Principal{}, domain.ErrNotFound
	}
	return r.Actors.Principal(ctx, userID)
}

// mayAsk returns the principal of the author and what the chat covers for them, when a run may answer them now. false:
// they may not use the chat or their account is gone, so their lines are no request. An error: that is not known now.
func (r *Runs) mayAsk(ctx context.Context, chat, author string) (auth.Principal, []domain.ProjectRef, bool, error) {
	refs, err := r.Svc.scope(ctx, chat, author)
	if err != nil || len(refs) == 0 {
		return auth.Principal{}, nil, false, err
	}
	p, err := r.actor(ctx, author)
	if errors.Is(err, domain.ErrNotFound) {
		r.log().Warn("orchestrator: author unknown, messages stay unanswered", "project", chat)
		return auth.Principal{}, nil, false, nil
	}
	if err != nil {
		return auth.Principal{}, nil, false, fmt.Errorf("reading the author's account: %w", err)
	}
	return p, refs, true, nil
}

// pending returns the messages (msgs is oldest first) the next run answers, all of one author: the oldest unanswered ones
// up to another person's, whose words wait for a run of their own. Messages in gaveUp
// start no run; they join the one a newer message of their author starts. Authors in skip are passed over.
func pending(msgs []domain.Message, answered int64, gaveUp map[string][]int64, skip map[string]bool) []domain.Message {
	var old, group []domain.Message // old: given up, of any author
	for _, m := range msgs {
		if m.Role != domain.RoleUser || skip[m.AuthorID] {
			continue
		}
		if slices.Contains(gaveUp[m.AuthorID], m.Seq) {
			old = append(old, m)
			continue
		}
		if m.Seq <= answered {
			continue
		}
		if len(group) > 0 && m.AuthorID != group[0].AuthorID {
			break
		}
		group = append(group, m)
	}
	if len(group) == 0 {
		return nil
	}
	first := group[0]
	old = slices.DeleteFunc(old, func(m domain.Message) bool { return m.AuthorID != first.AuthorID })
	return append(old, group...)
}

// dropGaveUp forgets the given-up messages before the oldest loaded one: no run can take them up any more.
func (st *projectState) dropGaveUp(oldest int64) {
	for author, seqs := range st.gaveUp { // setGaveUp replaces the map, this one stays as it is
		if kept := slices.DeleteFunc(slices.Clone(seqs), func(n int64) bool { return n < oldest }); len(kept) != len(seqs) {
			st.setGaveUp(author, kept)
		}
	}
}

// setGaveUp replaces the author's given-up messages; none: they are answered.
func (st *projectState) setGaveUp(author string, seqs []int64) {
	next := maps.Clone(st.gaveUp)
	if next == nil {
		next = map[string][]int64{}
	}
	if len(seqs) == 0 {
		delete(next, author)
	} else {
		next[author] = seqs
	}
	st.gaveUp = next
}

// start builds the prompt from the messages pending names and places the run. st is the caller's: under r.mu or a draft.
func (r *Runs) start(ctx context.Context, projectID string, st *projectState) error {
	st.needsStart = false // whoever sees it fail sets it again
	msgs, err := r.Svc.Repo.Messages(ctx, projectID, 0, domain.MaxHistory+50)
	if err != nil {
		return err
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 { // oldest first
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	answered, err := r.Svc.Repo.AnsweredUpTo(ctx, projectID)
	if err != nil {
		return err
	}
	if len(msgs) > 0 {
		st.dropGaveUp(msgs[0].Seq)
	}
	var group []domain.Message
	var actor auth.Principal
	var scope []domain.ProjectRef
	author, skip := "", map[string]bool{}
	for {
		if group = pending(msgs, answered, st.gaveUp, skip); len(group) == 0 {
			return nil
		}
		author = group[0].AuthorID
		var ok bool
		if actor, scope, ok, err = r.mayAsk(ctx, projectID, author); err != nil {
			return err
		}
		if ok {
			break
		}
		skip[author] = true // holds up nobody
	}
	inGroup := map[int64]bool{}
	seqs := make([]int64, 0, len(group))
	for _, m := range group {
		inGroup[m.Seq] = true
		seqs = append(seqs, m.Seq)
	}
	var history []domain.Message
	var own strings.Builder
	open := map[string][]int64{} // by author, the messages no run answered
	for _, m := range msgs {
		if inGroup[m.Seq] {
			continue
		}
		// An open message is asked in a run of its own, with its author's rights. Here the model could act on it with the
		// rights of this run's author, and again later (KIN-607).
		if m.Role == domain.RoleUser && (m.Seq > answered || slices.Contains(st.gaveUp[m.AuthorID], m.Seq)) {
			open[m.AuthorID] = append(open[m.AuthorID], m.Seq)
			continue
		}
		if !within(m.Projects, scope) {
			continue // written from a project the person no longer manages
		}
		m.Text = redact.Lines(m.Text)
		history = append(history, m)
	}
	for i := range group {
		if i > 0 {
			own.WriteString(domain.MessageBreak + "\n") // each message has its own first line
		}
		own.WriteString(group[i].Text + "\n")
		group[i].Text = redact.Lines(group[i].Text)
	}
	history = history[max(len(history)-domain.MaxHistory, 0):]
	_, main := domain.MainOwner(projectID)
	if !within(st.sessionScope, scope) {
		st.session = SessionRef{}
	}
	var book domain.ProjectBook
	if main {
		book = domain.NewProjectBook(scope, own.String())
	}
	input := domain.PromptInput{History: history, Pending: group, Tools: r.PanelTools}
	keys := map[string][]string{}
	for _, project := range scope {
		tasks, err := r.Brief.Tasks(ctx, project.ID)
		if err != nil {
			return err
		}
		for i := range tasks {
			keys[tasks[i].ID] = []string{tasks[i].Key, tasks[i].LocalKey}
			tasks[i].Title = redact.Text(tasks[i].Title)
			if main {
				book.Know(project.ID, tasks[i].Key)
				book.Know(project.ID, tasks[i].LocalKey)
			}
		}
		if main {
			input.Projects = append(input.Projects, domain.ProjectFacts{ProjectRef: project, Tasks: tasks})
		} else {
			input.Tasks = tasks
		}
	}
	last := group[len(group)-1]
	run := &domain.Run{ID: r.Svc.NewID(), ProjectID: projectID, Fence: r.fence(), State: domain.RunWaiting, Covers: last.Seq}
	if main {
		run.Projects = ids(scope)
	}
	if author != st.author.UserID {
		st.failures = 0 // the tries before were another person's
	}
	for a := range skip { // this run's answer moves the answered position past them, and they stay open
		st.setGaveUp(a, open[a])
	}
	st.run, st.since, st.seqs = run, r.Svc.Now(), seqs
	st.author, st.ownerText, st.keys, st.messageID = actor, own.String(), keys, last.ID
	input.Resumed = st.session.ID != ""
	st.input, st.scope, st.book = input, scope, book
	if st.turn, err = r.newTurn(ctx, projectID, group, own.String()); err != nil {
		return err
	}
	st.board, st.reading, st.needsRead = domain.TrackerBoard{}, false, r.Tracker != nil
	if st.needsRead {
		return nil // prepare sends it, outside the transaction this runs in
	}
	st.prompt = prompt(st.input)
	return r.place(ctx, st)
}

// prompt is a project chat's; a main chat's is composed once its runner is known.
func prompt(in domain.PromptInput) string {
	if in.Projects != nil {
		return ""
	}
	return domain.Prompt(in)
}

// compose writes the prompt of a main chat's run for the projects the target covers (KIN-653): their facts and the
// history written from them, nothing of the others. The CLI session is continued only on the same runner and CLI for the
// same projects: it holds what it was told before.
func (r *Runs) compose(st *projectState, t Target) (string, string, bool) {
	covered := slices.DeleteFunc(slices.Clone(st.scope), func(p domain.ProjectRef) bool { return !slices.Contains(t.Projects, p.ID) })
	if len(covered) == 0 {
		return "", "", false
	}
	in := st.input
	in.Projects = slices.DeleteFunc(slices.Clone(st.input.Projects), func(p domain.ProjectFacts) bool {
		return !slices.Contains(t.Projects, p.ID)
	})
	in.History = slices.DeleteFunc(slices.Clone(st.input.History), func(m domain.Message) bool { return !within(m.Projects, covered) })
	in.Partial = len(covered) < len(st.scope)
	resume := ""
	if s := st.session; s.ID != "" && s.RunnerID == t.RunnerID && s.Agent == t.Agent && sameProjects(st.sessionScope, ids(covered)) {
		resume = s.ID
	}
	in.Resumed = resume != ""
	st.run.Projects = ids(covered)
	return domain.Prompt(in), resume, true
}

func sameProjects(a, b []string) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(id string) bool { return !slices.Contains(b, id) })
}

func (r *Runs) fence() int64 {
	if r.NewFence != nil {
		return r.NewFence()
	}
	return r.Svc.Now().UnixNano()
}

// place sends the waiting run. st as in start.
func (r *Runs) place(ctx context.Context, st *projectState) error {
	run := st.run
	st.triedAt = r.Svc.Now()
	req := PlaceRequest{ProjectID: run.ProjectID, StepID: run.StepID(), Fence: run.Fence, Prompt: st.prompt, Session: st.session}
	owner, main := domain.MainOwner(run.ProjectID)
	stale := false
	if main {
		req.ProjectID, req.OwnerID, req.Projects, req.Prompt = "", owner, ids(st.scope), ""
		req.Compose = func(t Target) (string, string, bool) {
			// A run that waited long for a machine is built anew: its facts are old.
			if stale = run.Told && r.Svc.Now().Sub(st.since) > staleAfter; stale {
				return "", "", false
			}
			return r.compose(st, t)
		}
	}
	pl, ok, err := r.Placer.Place(ctx, req)
	if err != nil {
		run.Wait = "" // not known
		return fmt.Errorf("placing the orchestrator run: %w", err)
	}
	run.Wait = pl.Wait
	if stale {
		return r.rebuild(ctx, run.ProjectID, st)
	}
	if !ok {
		// Stays waiting; Tick tries again.
		if main && (pl.Wait == domain.WaitNoRunner || pl.Wait == domain.WaitNoAgent) && !run.Told {
			return r.tellNoMachine(ctx, st, domain.RunFailure(pl.Wait))
		}
		return nil
	}
	run.State, run.RunnerID, run.Agent = domain.RunRunning, pl.RunnerID, pl.Agent
	st.deadline = r.Svc.Now().Add(pl.Timeout + Grace)
	if !main {
		return nil
	}
	run.Uncovered = nil
	for _, u := range pl.Uncovered {
		if i := slices.IndexFunc(st.scope, func(p domain.ProjectRef) bool { return p.ID == u.ProjectID }); i >= 0 {
			u.Name = st.scope[i].Name
			run.Uncovered = append(run.Uncovered, u)
		}
	}
	return r.auditPlaced(ctx, st)
}

// staleAfter is how old the facts of a run that waited for a machine may be when it is sent.
const staleAfter = time.Minute

// rebuild replaces a waiting run, which nothing was sent for, with one built from the chat as it is now, under the same
// id. st as in start.
func (r *Runs) rebuild(ctx context.Context, chat string, st *projectState) error {
	old := st.run
	st.run = nil
	if err := r.start(ctx, chat, st); err != nil {
		st.run = old
		return err
	}
	if st.run != nil {
		st.run.ID = old.ID
	}
	return nil
}

// tellNoMachine says in the main chat, at once, that no machine can answer (KIN-653). The message stays unanswered and
// the run keeps waiting. It is not said twice in a row, over restarts too.
func (r *Runs) tellNoMachine(ctx context.Context, st *projectState, why domain.RunFailure) error {
	run := st.run
	run.Told = true
	last, err := r.Svc.Repo.Messages(ctx, run.ProjectID, 0, 1)
	if err != nil {
		return err
	}
	if len(last) > 0 && last[0].Notice.Code == domain.NoticeRunFailed && last[0].Notice.Params.Reason == why {
		return nil
	}
	text := "No machine can answer now: none that may serve your projects is online. Start a machine or give one access " +
		"to your projects. Your message is kept and answered as soon as there is one."
	if why == domain.FailNoAgent {
		text = "No AI program can answer now: sign one in on a machine or turn it on for your projects. Your message is " +
			"kept and answered as soon as one can."
	}
	if _, err := r.Svc.addAssistant(ctx, run.ProjectID, text, 0, domain.RunFailedNotice(why, "", true)); err != nil {
		return fmt.Errorf("telling that no machine can answer: %w", err)
	}
	return nil
}

// auditPlaced records which runner a main chat's run went to and what it was told of. st as in start.
func (r *Runs) auditPlaced(ctx context.Context, st *projectState) error {
	run := st.run
	d := map[string]string{"chat": "main", "runnerId": run.RunnerID, "agent": run.Agent}
	auditapp.AddList(d, "projects", run.Projects)
	out := make([]string, 0, len(run.Uncovered))
	for _, u := range run.Uncovered {
		out = append(out, u.ProjectID+" "+string(u.Reason))
	}
	auditapp.AddList(d, "uncovered", out)
	return r.Svc.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(st.author), Kind: KindRunPlaced,
		Subject: "orchestrator_run:" + run.ID, Details: d})
}

// scopedRetry is how often a waiting run over several projects is offered to the runners again (KIN-665).
const scopedRetry = 20 * time.Second

// Tick places waiting runs, starts the ones that could not be started, ends the ones past their time and is called every
// few seconds.
func (r *Runs) Tick(ctx context.Context) {
	r.mu.Lock()
	var due []string // the database is asked only for these
	for pid, st := range r.projects {
		if run := st.run; run == nil && st.needsStart || run != nil && (run.State == domain.RunWaiting || r.Svc.Now().After(st.deadline)) {
			due = append(due, pid)
		}
	}
	r.mu.Unlock()
	for _, pid := range due {
		r.prepare(ctx, pid) // a run whose tracker was not read yet
		if err := r.change(ctx, pid, func(ctx context.Context, st *projectState) error { return r.tick(ctx, pid, st) }); err != nil {
			r.log().Warn("orchestrator run not placed", "project", pid, "err", err)
			r.startLater(pid, false) // only if there is still no run
		}
	}
}

// tick is Tick for one project. The caller holds r.mu.
func (r *Runs) tick(ctx context.Context, projectID string, st *projectState) error {
	run, now := st.run, r.Svc.Now()
	switch {
	case run == nil && st.needsStart:
		return r.start(ctx, projectID, st)
	case run == nil: // answered or stopped meanwhile
	case run.State == domain.RunWaiting && !run.Told && now.Sub(st.since) > WaitLimit:
		r.finish(ctx, projectID, st, domain.FailNoRunner, "")
	case run.State == domain.RunWaiting && !st.needsRead:
		// Placing a main chat's run asks about every project inside the only writer's transaction: not at every tick.
		if _, main := domain.MainOwner(projectID); main && now.Sub(st.triedAt) < scopedRetry {
			return nil
		}
		return r.place(ctx, st)
	case run.State == domain.RunRunning && now.After(st.deadline):
		_ = r.Placer.Cancel(ctx, run.RunnerID, run.StepID(), run.Fence, "timeout")
		r.finish(ctx, projectID, st, domain.FailTimeout, "")
	}
	return nil
}

// finish ends the run as failed, tells the chat and, within MaxAttempts, runs the unanswered messages again by itself:
// the owner is never asked to send them twice. After the last try they step aside and what else waits is run. detail is the
// runner's own (untrusted) words, for FailAgent only. st as in start.
func (r *Runs) finish(ctx context.Context, projectID string, st *projectState, why domain.RunFailure, detail string) {
	run := st.run
	run.State = domain.RunFailed
	st.run, st.last = nil, run
	// The next try starts a fresh CLI session (KIN-640): a resumed one grows with every message and would hit its token
	// cap again and again. The chat's history is in the prompt either way.
	st.session = SessionRef{}
	st.failures++
	retry := st.failures < MaxAttempts
	detail = oneLine(detail)
	text := "The orchestrator could not answer: " + failureText(why, detail) + "."
	if retry {
		text += " Trying again."
	}
	if _, err := r.Svc.addAssistant(ctx, projectID, text, 0, domain.RunFailedNotice(why, detail, retry), run.Projects...); err != nil {
		r.log().Warn("orchestrator failure not posted", "project", projectID, "err", err)
	}
	if !retry {
		st.setGaveUp(st.author.UserID, st.seqs)
		st.failures = 0 // what waits has its own tries
	}
	if err := r.start(ctx, projectID, st); err != nil {
		st.needsStart = st.run == nil
		r.log().Warn("orchestrator run not started after a failure", "project", projectID, "err", err)
	}
}

// Stop ends the project's current run at a person's request (KIN-576) and returns the chat's message about it. p needs the
// right to write to the chat (domain.ErrNotFound without it); runID must name the waiting or running run
// (domain.ErrRunOver otherwise: a slow tap never ends another run). The message marks what the run answers as answered, so
// neither a retry nor a restart runs it again; messages written after the run started are answered by the next one. An
// answer the runner already gave wins: its actions finish. Tasks are never touched.
func (r *Runs) Stop(ctx context.Context, p auth.Principal, projectID, runID string) (domain.Message, error) {
	if err := r.Svc.authorize(ctx, p, projectID); err != nil {
		return domain.Message{}, err
	}
	// From here on the stop is carried through even if the client is gone.
	ctx = context.WithoutCancel(ctx)
	m, err := r.stop(ctx, p, projectID, runID)
	if err != nil {
		return domain.Message{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := r.next(ctx, projectID); err != nil {
		r.log().Warn("orchestrator next run not started", "project", projectID, "err", err)
	}
	return m, nil
}

// stop stores the message, the audit entry and the runner's cancel in one transaction and ends the run only once that is
// committed: r.mu is held until then, so nobody sees a run that is over in memory and not in the chat, or the reverse.
func (r *Runs) stop(ctx context.Context, p auth.Principal, projectID, runID string) (m domain.Message, err error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	var st *projectState
	locked := false
	defer func() {
		if locked {
			r.mu.Unlock()
		}
	}()
	if err = r.Svc.Tx.InTx(ctx, func(ctx context.Context) error {
		r.mu.Lock() // after the transaction began, see change
		locked = true
		st = r.projects[projectID]
		if st == nil || st.run == nil || st.run.ID != runID {
			return domain.ErrRunOver
		}
		run := st.run
		var err error
		if m, err = r.Svc.addAssistant(ctx, projectID, "Stopped.", run.Covers, domain.Notice{Code: domain.NoticeStopped}); err != nil {
			return err
		}
		e := auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindRunStopped, ProjectID: projectID,
			Subject: "orchestrator_run:" + run.ID, Details: map[string]string{"state": string(run.State)}}
		if _, main := domain.MainOwner(projectID); main {
			e.ProjectID, e.Details["chat"] = "", "main"
		}
		if err := r.Svc.Audit.Record(ctx, e); err != nil {
			return err
		}
		if run.State == domain.RunRunning {
			// Not fatal: the run is over here, so the runner's next report of it is stale and stops it there.
			if err := r.Placer.Cancel(ctx, run.RunnerID, run.StepID(), run.Fence, "stopped"); err != nil {
				r.log().Warn("stopped orchestrator run not cancelled on its runner", "project", projectID, "err", err)
			}
		}
		return nil
	}); err != nil {
		return domain.Message{}, fmt.Errorf("stopping the orchestrator run: %w", err)
	}
	st.run.State = domain.RunStopped
	st.run, st.last, st.failures = nil, st.run, 0
	st.setGaveUp(st.author.UserID, nil)
	return m, nil
}

// failureText is the English sentence for clients that do not know the reason codes.
func failureText(why domain.RunFailure, detail string) string {
	switch why {
	case domain.FailNoRunner:
		return "no runner could take the request in time"
	case domain.FailTimeout:
		return "no answer in time"
	case domain.FailChangedFiles:
		return "the run changed files, which it may not"
	}
	return detail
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
	return r.report(ctx, step, runnerID, fence, func(ctx context.Context, pid string, st *projectState) error {
		r.finish(ctx, pid, st, domain.FailAgent, reason)
		return nil
	})
}

// ChangedFiles stops a run whose CLI changed files: it must only read.
func (r *Runs) ChangedFiles(ctx context.Context, step, runnerID string, fence int64) error {
	return r.report(ctx, step, runnerID, fence, func(ctx context.Context, pid string, st *projectState) error {
		_ = r.Placer.Cancel(ctx, runnerID, step, fence, "read-only")
		r.finish(ctx, pid, st, domain.FailChangedFiles, "")
		return nil
	})
}

// Complete applies the run's answer, only while the run is RUNNING under this runner and fence. The output and the
// session id are the runner's untrusted report. The reply, the actions with their effects and the end of the run are one
// transaction: an answer that is not committed is applied from the start when the runner sends it again.
func (r *Runs) Complete(ctx context.Context, step, runnerID string, fence int64, output, session string) error {
	return r.report(ctx, step, runnerID, fence, func(ctx context.Context, pid string, st *projectState) error {
		return r.answer(ctx, pid, st, output, session)
	})
}

// answer stores the reply, runs its actions and starts the next run. st is a draft.
func (r *Runs) answer(ctx context.Context, pid string, st *projectState, output, session string) error {
	run := st.run
	run.State = domain.RunAnswered
	st.run, st.last, st.failures = nil, run, 0
	st.setGaveUp(st.author.UserID, nil)
	if session != "" {
		st.session = SessionRef{ID: session, RunnerID: run.RunnerID, Agent: run.Agent}
		st.sessionScope = run.Projects
	}
	reply := domain.ParseReply(output)
	out := redact.Lines(reply.Text)
	if out == "" {
		out = "Done."
	}
	dropped := ""
	if reply.Dropped > 0 {
		dropped = fmt.Sprintf("\n\n(%d more actions were dropped: at most %d per answer.)", reply.Dropped, domain.MaxActionsPerRun)
	}
	// Within the limit: an answer that is refused for its length would be reported again and again.
	out = domain.CutReply(out, domain.MaxTextLen-len(dropped)) + dropped
	if _, err := r.Svc.addAssistant(ctx, pid, out, run.Covers, domain.Notice{}, run.Projects...); err != nil {
		return fmt.Errorf("storing the reply: %w", err)
	}
	if len(run.Uncovered) > 0 {
		// A message of its own, of the projects it names: history never takes it to a run that may not be told of them.
		left := make([]string, len(run.Uncovered))
		for i, u := range run.Uncovered {
			left[i] = u.ProjectID
		}
		if _, err := r.Svc.addAssistant(ctx, pid, domain.UncoveredLine(run.Uncovered, st.ownerText), run.Covers, domain.Notice{}, left...); err != nil {
			return fmt.Errorf("storing what was not covered: %w", err)
		}
	}
	_, main := domain.MainOwner(pid)
	words := st.ownerText
	if main {
		words = st.book.Words // naming a project is no part of what is asked about it
	}
	turn := st.turn
	gate, spent := turn.fork(words, st.board, main)
	// start replaces the run's author, message and turn.
	actor, messageID := st.author, st.messageID
	policy := r.policy(policyInput{words: st.ownerText, own: words, keys: st.keys, main: main, gate: gate, spent: spent,
		told:    func() bool { return main || hasTasks(st.input) || turn.hasRead() },
		allow:   func() bool { return st.allowAuto(r.Svc.Now()) },
		created: turn.wasCreated})
	var actions []domain.Routed
	for _, raw := range reply.Actions {
		for _, a := range gate.Expand(raw) {
			if !main {
				actions = append(actions, domain.Routed{ProjectID: pid, Payload: a})
				continue
			}
			routed, err := r.route(ctx, st.book, a)
			if err != nil {
				return err
			}
			actions = append(actions, onlyCovered(routed, st.scope, run.Projects)...)
		}
	}
	later := &deferred{}
	// The tracker's actions run once this answer is committed, in the order they were asked.
	r.Svc.Tx.AtCommit(ctx, &r.mu, func() {
		if run := later.run; len(run) > 0 {
			r.spawn(func() {
				for _, f := range run {
					f()
				}
			})
		}
	})
	// What the model did with a tool is not done again because it says so once more.
	actions = slices.DeleteFunc(actions, turn.did)
	for _, a := range actions[:min(len(actions), domain.MaxActionsPerRun)] {
		var rec domain.ActionRecord
		var err error
		if main && slices.ContainsFunc(run.Uncovered, func(u domain.Uncovered) bool { return u.ProjectID == a.ProjectID }) {
			rec, err = r.Svc.refuseUncovered(ctx, actor, pid, a.ProjectID, messageID, a.Payload)
		} else {
			rec, err = r.Svc.SubmitIn(withDeferred(ctx, later), actor, pid, a.ProjectID, messageID, a.Payload, policy)
		}
		if errors.Is(err, domain.ErrNotFound) {
			// The author lost the right to use the project: audited by Submit, nothing stored; the rest is not tried.
			r.log().Warn("orchestrator actions refused: caller may not use the project", "project", pid)
			break
		}
		if err != nil {
			r.log().Warn("orchestrator action not decided", "project", pid, "type", rec.Type, "err", err)
		}
	}
	if err := r.start(ctx, pid, st); err != nil { // the messages that came meanwhile
		st.needsStart = st.run == nil
		r.log().Warn("orchestrator next run not started", "project", pid, "err", err)
	}
	return nil
}

// onlyCovered keeps of one action's routing what the run could know of (KIN-653): a choice between projects offers the
// covered ones, and an action meant for an uncovered project alone stays, to be refused with its reason.
func onlyCovered(routed []domain.Routed, scope []domain.ProjectRef, covered []string) []domain.Routed {
	out := func(a domain.Routed) bool {
		return !slices.Contains(covered, a.ProjectID) && slices.ContainsFunc(scope, func(p domain.ProjectRef) bool { return p.ID == a.ProjectID })
	}
	if kept := slices.DeleteFunc(slices.Clone(routed), out); len(kept) > 0 {
		return kept
	}
	return routed[:min(len(routed), 1)]
}

// route turns one action of a main chat into actions on the projects it is meant for.
func (r *Runs) route(ctx context.Context, book domain.ProjectBook, raw []byte) ([]domain.Routed, error) {
	var failed error
	out := book.Route(raw, func(taskID string) string {
		id, err := r.Svc.Tasks.ProjectOf(ctx, taskID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			failed = fmt.Errorf("looking up task: %w", err)
		}
		return id
	})
	return out, failed
}

// policyInput is what a run's policy judges an action by.
type policyInput struct {
	words string              // the author's messages the run answers
	own   string              // those without the project names of a main chat: what a task control is read from
	keys  map[string][]string // task id -> the keys the UI shows for it
	main  bool
	gate  *domain.Gate
	spent *counters
	// told: the run has read text that could have asked for something, so even the mild actions need their task named.
	told    func() bool
	allow   func() bool // counts one action against the hourly limit
	created func(key string) bool
}

// hasTasks reports that the prompt gave a task: its title is text other people wrote (KIN-665).
func hasTasks(in domain.PromptInput) bool {
	return len(in.Tasks) > 0 || in.Tracker != nil && (len(in.Tracker.Named) > 0 || len(in.Tracker.Board.Tasks) > 0)
}

// policy decides which of a run's actions run on their own (KIN-539), whether the model asked for them in its answer or
// with a tool (KIN-654). The model's output is untrusted: repository files, task titles and other people's lines can
// make it emit anything, and each action runs with the owner's rights. So only the owner's own words authorise the
// dangerous ones: cancel, interrupt and a plan revision run without a tap only for a task the owner's message names (its
// id or key), create_task only when the message asks for something new; every other one is held as a card to confirm.
// Pause, resume and reorder stay automatic only for a run that was given no task's title: with one, their tasks must be
// named (KIN-665). A note runs on its own only for a named task and in the owner's own words. The caps and the
// hourly rate bound what even a named or asked-for action can do in a burst. A main chat reads what people wrote in all
// the projects and acts in all of them, so there pause, resume and reorder always need their task named and a plan is
// never revised unasked (KIN-652).
func (r *Runs) policy(in policyInput) Policy {
	derived := createTitles(in.words)
	gate, spent := in.gate, in.spent
	said := domain.Addressed(in.own)
	asked := func(t domain.ActionType, id string) string {
		return domain.AskedFor(in.own, t, append([]string{id}, in.keys[id]...))
	}
	return func(a *domain.Action) (Verdict, string) {
		if a.Choice {
			return VerdictHold, "" // one of several: the person picks
		}
		if in.main && a.Type == domain.ActionRevisePlan || a.Type == domain.ActionNoteTask && !gate.Said(a.Text, 1) {
			return VerdictHold, ""
		}
		switch a.Type {
		case domain.ActionAnswer:
			return VerdictRun, ""
		case domain.ActionStartTask, domain.ActionCreateIssue, domain.ActionCommentIssue, domain.ActionSetStage:
			added := func() bool { return a.Type == domain.ActionStartTask && in.created(a.Key) && gate.AllowCreatedStart() }
			if !gate.Allow(a) && !added() {
				return VerdictHold, ""
			}
		case domain.ActionPauseTask, domain.ActionResumeTask, domain.ActionNoteTask, domain.ActionReorder:
			if a.Type == domain.ActionNoteTask || in.told() {
				for _, id := range a.Tasks() {
					source := said
					if a.Type != domain.ActionNoteTask {
						source = asked(a.Type, id)
					}
					if !named(source, id, in.keys[id]) {
						return VerdictHold, ""
					}
				}
			}
		case domain.ActionCancelTask, domain.ActionInterruptTask, domain.ActionRevisePlan:
			source := said
			if a.Type != domain.ActionRevisePlan {
				source = asked(a.Type, a.TaskID)
			}
			if !named(source, a.TaskID, in.keys[a.TaskID]) || spent.destructive >= MaxDestructivePerRun {
				return VerdictHold, ""
			}
			spent.destructive++
		case domain.ActionCreateTask:
			// Only the owner's words create a task unasked: the title is the one the server derives from the message and
			// the body is the message itself. A model version that differs is held as a card showing it (KIN-562).
			i, body := derivedTitle(derived, spent.used, a.Title), domain.BodyFence(in.words)
			if i < 0 || !ownBody(a.Text, in.words) || len(body) > domain.MaxTextLen || spent.creates >= MaxCreatesPerRun {
				return VerdictHold, ""
			}
			spent.used[i], a.Title, a.Text = true, derived[i], body
			spent.creates++
		}
		if !in.allow() {
			return VerdictReject, domain.ReasonRateLimited
		}
		return VerdictRun, ""
	}
}

// allowAuto counts one action that runs on its own against the project's hourly limit.
func (st *projectState) allowAuto(now time.Time) bool {
	var kept []time.Time // a new list: the committed state shares the old one with a draft
	for _, t := range st.autoAt {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	ok := len(kept) < MaxAutoPerHour
	if ok {
		kept = append(kept, now)
	}
	st.autoAt = kept
	return ok
}

// The create phrase (KIN-562): an imperative that opens a clause, optionally after a polite lead-in, then the task noun
// right away or after an article. "issue" and "file" are not triggers, nor is anything mid-sentence ("I want to make ...").
const (
	phraseNoun   = `(?:task|ticket|задачу|тикет)`
	phraseArt    = `(?:(?:a|an|the|new|one|another|нов(?:ую|ый|ая)|одну|ещ[её])\s+){0,3}`
	phraseVerb   = `(?:create|make|add|open|start|созда(?:й|йте)|заведи(?:те)?|сделай(?:те)?|добавь(?:те)?|открой(?:те)?)`
	phraseInf    = `(?:создать|завести|сделать|добавить|открыть)`
	phrasePolite = `(?:(?:please|пожалуйста|can\s+you|could\s+you|можешь|можете)\s+)`
	phraseConj   = `(?:(?:and|then|also|but|и|а|но|потом|затем)\s+)?`
)

var createPhrase = regexp.MustCompile(`(?i)^\s*` + phraseConj + `(?:` + phrasePolite + `{1,3}(?:` + phraseVerb + `|` + phraseInf + `)|` + phraseVerb + `)\s+` +
	phraseArt + phraseNoun + `(?:[^\p{L}\p{N}]|$)`)

// existingKey is a title that is a task's key, typed or dictated.
var existingKey = regexp.MustCompile(`^(?:\p{L}[\p{L}\p{N}_]{0,31}-\d+(?:[^\p{L}\p{N}]|$)|\p{L}{2,10} \d+$)`)

// createTitles returns, for each explicit create request in the owner's text, the title the server derives for it: the
// rest of the clause after the phrase, cleaned. Only the first line of a message asks (KIN-665): the lines after it are
// the task's description, and what was pasted or retold creates nothing. A clause is a request only if it opens with the
// phrase, its sentence does not end in "?" and it holds no negator. Nothing the model wrote takes part.
func createTitles(text string) []string {
	var out []string
	for _, line := range domain.FirstLines(text) {
		if domain.TakesBack(line) {
			continue
		}
		line = domain.PoliteComma.ReplaceAllString(line, "$1 ")
		start := 0
		for _, loc := range append(domain.SentenceEnd.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
			sentence, end := line[start:loc[0]], line[loc[0]:loc[1]]
			start = loc[1]
			// A question is not a request, in any of its clauses ("create a task, or maybe not?").
			if strings.ContainsAny(end, "?？") {
				continue
			}
			for _, clause := range domain.ClauseSplit.Split(sentence, -1) {
				m := createPhrase.FindStringIndex(clause)
				if m == nil && domain.Retold(clause) {
					return out // the rest is somebody else's
				}
				if m == nil && !domain.LeadsOn(clause) {
					break // what comes before a request here shows it for part of another text
				}
				if m == nil || domain.Negated(clause) {
					continue
				}
				// "Open task ABC-1" asks about a task there is, not for a new one (KIN-665).
				if t := cleanTitle(thenStart.ReplaceAllString(clause[m[1]:], "")); t != "" && !existingKey.MatchString(t) {
					out = append(out, t)
				}
			}
		}
	}
	return out
}

// thenStart is the "and run it" after what a new task is to do: no part of its title.
var thenStart = regexp.MustCompile(`(?i)\s+(?:и|and|then)\s+(?:сразу\s+)?(?:запусти(?:те)?|запускай|стартуй|start|run)(?:\s+(?:её|ее|его|it))?(?:\s+сразу)?\s*$`)

// cleanTitle makes owner text a single-line title: control characters (newlines too) and backticks removed, whitespace
// collapsed, leading separators dropped, cut to domain.MaxTitleLen bytes on a character boundary. Empty when no letter or digit is left.
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			return -1
		case unicode.IsControl(r) || unicode.IsSpace(r):
			return ' '
		}
		return r
	}, s)
	s = strings.Trim(strings.Join(strings.Fields(s), " "), " :-–—")
	if len(s) > domain.MaxTitleLen {
		s = s[:domain.MaxTitleLen]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s = strings.TrimSpace(s)
	}
	if !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return ""
	}
	return s
}

// derivedTitle finds the unused derived title the model's title equals (case and spacing aside); -1 when none does.
func derivedTitle(derived []string, used map[int]bool, model string) int {
	model = strings.Join(strings.Fields(model), " ")
	for i, d := range derived {
		if !used[i] && strings.EqualFold(d, model) {
			return i
		}
	}
	return -1
}

// ownBody reports whether a create's body is empty or exactly the owner's message (plain or fenced): the model's own body
// text never rides along with an unconfirmed create (KIN-556).
func ownBody(body, owner string) bool {
	b := domain.Clean(body) // as ParseAction left it
	return b == "" || b == domain.Clean(owner) || b == domain.Clean(domain.BodyFence(owner))
}

// named reports whether the owner's text names the task by its id or any key the UI shows for it, typed or dictated.
func named(text, id string, keys []string) bool {
	if mentions(text, id) {
		return true
	}
	for _, k := range keys {
		if mentions(text, k) || k != "" && domain.DictatesKey(text, k) {
			return true
		}
	}
	return false
}

// mentions reports whether text contains needle as a word of its own: not inside a longer id or key, nor inside an
// address, a path or a file name (KIN-665).
func mentions(text, needle string) bool {
	if needle == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], needle)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(needle)
		if (i == 0 || !isIDByte(text[i-1]) && !isPathByte(text[i-1]) && text[i-1] != '.') &&
			(end == len(text) || !isIDByte(text[end]) && !isPathByte(text[end]) && (text[end] != '.' || end+1 == len(text) || !isIDByte(text[end+1]))) {
			return true
		}
		from = i + 1
	}
}

func isIDByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

func isPathByte(c byte) bool { return strings.IndexByte("/\\=&@#", c) >= 0 }

// Live is what a reader of the project's chat sees of the current (or latest) run.
type Live struct {
	RunID   string
	State   domain.RunState // "" when the project has no run in memory
	Running bool
	Wait    domain.WaitReason // while waiting: why, "" when not known
	// Uncovered (a main chat's run) are the projects it was not told of, as far as the reader still manages them.
	Uncovered []domain.Uncovered
	Tools     ToolsPage
}

// Live returns the run's state and its tool calls after the cursor, for anyone who may use the project.
func (r *Runs) Live(ctx context.Context, p auth.Principal, projectID string, cursor int64) (Live, error) {
	refs, err := r.Svc.reach(ctx, p, projectID)
	if err != nil {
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
	if run.State == domain.RunWaiting {
		out.Wait = run.Wait
	}
	out.Tools.Next = cursor
	for _, u := range run.Uncovered {
		if within([]string{u.ProjectID}, refs) {
			out.Uncovered = append(out.Uncovered, u)
		}
	}
	// What a run of the main chat did stays with what it covered: after a project left the person's reach, not shown.
	if r.Tools != nil && run.State != domain.RunWaiting && within(run.Projects, refs) {
		page, err := r.Tools.Tools(ctx, run.StepID(), run.Fence, cursor, out.Running)
		if err != nil {
			return Live{}, err
		}
		out.Tools = page
	}
	return out, nil
}
