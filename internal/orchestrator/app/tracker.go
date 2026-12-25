package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// The orchestrator and the project's tracker (KIN-650). A tracker may take seconds to answer, so nothing here reads or
// writes it inside a database transaction: a run is prepared after the one that made it committed, and the actions of an
// answer run after the answer's.

// Tracker reads the project's tracker as the person sees it, for a run's prompt.
type Tracker interface {
	Board(ctx context.Context, actor auth.Principal, projectID string) (domain.TrackerBoard, error)
	Task(ctx context.Context, actor auth.Principal, projectID, key string) (domain.TrackerTask, error)
}

// Issues says what the person may see of the tracker tasks actions name; one it leaves out is shown by its key alone.
type Issues interface {
	Describe(ctx context.Context, actor auth.Principal, projectID string, keys []string) (map[string]domain.IssueRef, error)
}

// prepareTimeout bounds the reading of the tracker for one run.
const prepareTimeout = 30 * time.Second

type confirmedKey struct{}

// Confirmed reports that the action being executed was confirmed by a person who was shown its texts.
func Confirmed(ctx context.Context) bool {
	ok, _ := ctx.Value(confirmedKey{}).(bool)
	return ok
}

type createdKey struct{}

// JustCreated reports that the action follows the tracker task it names being created: the panel's copy of the tracker may
// not have it yet.
func JustCreated(ctx context.Context) bool {
	ok, _ := ctx.Value(createdKey{}).(bool)
	return ok
}

type deferredKey struct{}

// deferred collects the executions that wait for the surrounding transaction to commit.
type deferred struct{ run []func() }

func withDeferred(ctx context.Context, d *deferred) context.Context {
	return context.WithValue(ctx, deferredKey{}, d)
}

func deferredOf(ctx context.Context) *deferred {
	d, _ := ctx.Value(deferredKey{}).(*deferred)
	return d
}

// startCreated starts the agent on the task a create_issue has just added, as the next action of the same message.
func (s *Service) startCreated(ctx context.Context, p auth.Principal, rec domain.ActionRecord, act domain.Action, key string) {
	if act.Type != domain.ActionCreateIssue || !act.Start || key == "" {
		return
	}
	payload, _ := json.Marshal(map[string]string{"type": string(domain.ActionStartTask), "key": key})
	if _, err := s.SubmitIn(context.WithValue(context.WithoutCancel(ctx), createdKey{}, true), p, rec.Chat(), rec.ProjectID, rec.MessageID, payload, nil); err != nil && s.Logger != nil {
		s.Logger.Warn("orchestrator: the created task was not started", "action", rec.ID, "key", key, "err", err)
	}
}

// dropOtherChoices dismisses the other cards of a choice one of which was confirmed.
func (s *Service) dropOtherChoices(ctx context.Context, p auth.Principal, chosen domain.ActionRecord) error {
	recent, err := s.Repo.Actions(ctx, chosen.Chat(), 0, DefaultPage)
	if err != nil {
		return err
	}
	var errs []error
	for _, rec := range recent {
		if rec.ID == chosen.ID || rec.Status != domain.StatusPending || !sameChoice(chosen, rec) {
			continue
		}
		claimed, err := s.Repo.ClaimAction(ctx, rec.ID, domain.StatusPending, domain.StatusDismissed)
		if err == nil && claimed {
			err = s.Audit1(ctx, p, rec, KindActionDismissed, domain.StatusDismissed, "")
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// describe gives the records the tracker tasks they are about, as this person may see them. A created task's key is what
// its execution reported, and is moved from there onto the card.
func (s *Service) describe(ctx context.Context, p auth.Principal, projectID string, recs []domain.ActionRecord) {
	var keys []string
	for i := range recs {
		act, err := domain.ParseAction([]byte(recs[i].Payload))
		if err != nil || !act.Type.Tracker() {
			continue
		}
		key := act.Key
		if act.Type == domain.ActionCreateIssue {
			switch {
			case recs[i].Status == domain.StatusApplied && recs[i].Result != "":
				key, recs[i].Result = recs[i].Result, ""
			case recs[i].Status == domain.StatusAccepted:
				key = "…" // under way: the card is read again while it has a task
			}
		}
		if key == "" {
			continue
		}
		recs[i].Issue = &domain.IssueRef{Key: key}
		if key != "…" {
			keys = append(keys, key)
		}
	}
	if s.Issues == nil || len(keys) == 0 {
		return
	}
	found, err := s.Issues.Describe(ctx, p, projectID, keys)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("orchestrator actions' tracker tasks not read", "project", projectID, "err", err)
		}
		return
	}
	for i := range recs {
		if recs[i].Issue == nil {
			continue
		}
		if ref, ok := found[recs[i].Issue.Key]; ok {
			recs[i].Issue = &ref
		}
	}
}

// spawn runs fn beside the run loop; Wait waits for it.
func (r *Runs) spawn(fn func()) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		fn()
	}()
}

// Wait returns once the tracker's reads and actions started so far are over.
func (r *Runs) Wait() { r.wg.Wait() }

// prepare reads the tracker for a run that waits for it, then sends the run. It must not be called in a transaction.
func (r *Runs) prepare(ctx context.Context, projectID string) {
	r.mu.Lock()
	st := r.state(projectID)
	if st.run == nil || !st.needsRead || st.reading {
		r.mu.Unlock()
		return
	}
	st.reading = true
	// The fence tells a run rebuilt under the same id (KIN-653) from the one this read is for.
	fence, actor, words := st.run.Fence, st.author, st.ownerText
	scope, book := st.scope, st.book.Clone()
	_, main := domain.MainOwner(projectID)
	r.mu.Unlock()
	ctx, stop := r.Svc.untilShutdown(context.WithoutCancel(ctx))
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	var tracker domain.TrackerContext
	var projects []domain.TrackerContext
	var board domain.TrackerBoard
	if main {
		projects, board = r.readAll(ctx, actor, scope, book)
	} else {
		tracker = r.read(ctx, actor, projectID, words)
		board = tracker.Board
	}
	err := r.change(ctx, projectID, func(ctx context.Context, st *projectState) error {
		if st.run == nil || st.run.Fence != fence || !st.needsRead {
			return nil // stopped or failed meanwhile
		}
		st.needsRead, st.reading = false, false
		if main {
			facts := slices.Clone(st.input.Projects)
			for i := range facts {
				facts[i].Tracker = &projects[i]
			}
			st.input.Projects, st.book = facts, book
		} else {
			st.input.Tracker = &tracker
		}
		st.prompt, st.board = prompt(st.input), board
		return r.place(ctx, st)
	})
	if err != nil {
		r.log().Warn("orchestrator run not placed", "project", projectID, "err", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.state(projectID); st.run != nil && st.run.Fence == fence {
		st.reading = false // a failed change restored it
	}
}

// read gathers what the run is told of the tracker: the board and the tasks the owner's words name.
func (r *Runs) read(ctx context.Context, actor auth.Principal, projectID, words string) domain.TrackerContext {
	board, err := r.Tracker.Board(ctx, actor, projectID)
	if err != nil {
		r.log().Warn("orchestrator: tracker not read", "project", projectID, "err", err)
		return domain.TrackerContext{Problem: "it did not answer"}
	}
	out := domain.TrackerContext{Board: board}
	keys, choices := domain.Named(words, board)
	out.Choices = choices
	for _, key := range keys[:min(len(keys), domain.MaxTrackerNamed)] {
		task, err := r.Tracker.Task(ctx, actor, projectID, key)
		if err != nil {
			task = domain.TrackerTask{Key: key, Problem: "there is no such task here, or it cannot be read"}
		}
		out.Named = append(out.Named, task)
	}
	return out
}

// MaxTrackerProjects bounds the projects whose tracker a run of the main chat reads.
const MaxTrackerProjects = 20

// readAll is read for a main chat: each project's board, then the tasks the owner's words name, in whichever projects
// they are. It records the boards' keys in book and returns what is told of each project of the scope, and one board of
// them all for the gate. When the owner's words name one project, titles are looked for in it alone.
func (r *Runs) readAll(ctx context.Context, actor auth.Principal, scope []domain.ProjectRef, book domain.ProjectBook) ([]domain.TrackerContext, domain.TrackerBoard) {
	out := make([]domain.TrackerContext, len(scope))
	var all domain.TrackerBoard
	for i, p := range scope {
		if i >= MaxTrackerProjects {
			out[i] = domain.TrackerContext{Problem: "not read: there are too many projects, ask about this one by name"}
			continue
		}
		read := r.Tracker.Board
		if g, ok := r.Tracker.(Glancer); ok {
			read = g.Glance
		}
		board, err := read(ctx, actor, p.ID)
		if err != nil {
			r.log().Warn("orchestrator: tracker not read", "project", p.ID, "err", err)
			out[i] = domain.TrackerContext{Problem: "it did not answer"}
			continue
		}
		out[i].Board = board
		for _, s := range board.Stages {
			if !slices.Contains(all.Stages, s) {
				all.Stages = append(all.Stages, s)
			}
		}
		all.Closing = append(all.Closing, board.Closing...)
		other := len(book.Named) == 1 && book.Named[0] != p.ID
		for _, t := range board.Tasks {
			book.Know(p.ID, t.Key)
			if other {
				t.Title = ""
			}
			all.Tasks = append(all.Tasks, t)
		}
	}
	keys, choices := domain.Named(book.Words, all)
	index := map[string]int{}
	for i, p := range scope {
		index[p.ID] = i
	}
	named := 0
	for _, key := range keys {
		for _, projectID := range book.ProjectsOf(key) {
			if named >= domain.MaxTrackerNamed {
				break
			}
			named++
			task, err := r.Tracker.Task(ctx, actor, projectID, key)
			if err != nil {
				task = domain.TrackerTask{Key: key, Problem: "there is no such task here, or it cannot be read"}
			}
			out[index[projectID]].Named = append(out[index[projectID]].Named, task)
		}
	}
	for _, group := range choices {
		for i := range out {
			var here []string
			for _, t := range out[i].Board.Tasks {
				if slices.Contains(group, t.Key) {
					here = append(here, t.Key)
				}
			}
			if len(here) > 0 {
				out[i].Choices = append(out[i].Choices, here)
			}
		}
	}
	return out, all
}
