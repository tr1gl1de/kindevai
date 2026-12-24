package app

import (
	"context"
	"encoding/json"
	"errors"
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
	if _, err := s.SubmitWith(context.WithValue(context.WithoutCancel(ctx), createdKey{}, true), p, rec.ProjectID, rec.MessageID, payload, nil); err != nil && s.Logger != nil {
		s.Logger.Warn("orchestrator: the created task was not started", "action", rec.ID, "key", key, "err", err)
	}
}

// dropOtherChoices dismisses the other cards of a choice one of which was confirmed.
func (s *Service) dropOtherChoices(ctx context.Context, p auth.Principal, chosen domain.ActionRecord) error {
	recent, err := s.Repo.Actions(ctx, chosen.ProjectID, 0, DefaultPage)
	if err != nil {
		return err
	}
	var errs []error
	for _, rec := range recent {
		if rec.ID == chosen.ID || rec.Status != domain.StatusPending || rec.MessageID != chosen.MessageID || rec.Type != chosen.Type {
			continue
		}
		if a, err := domain.ParseAction([]byte(rec.Payload)); err != nil || !a.Choice {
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
	id, actor, words := st.run.ID, st.author, st.ownerText
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), prepareTimeout)
	defer cancel()
	tracker := r.read(ctx, actor, projectID, words)
	err := r.change(ctx, projectID, func(ctx context.Context, st *projectState) error {
		if st.run == nil || st.run.ID != id || !st.needsRead {
			return nil // stopped or failed meanwhile
		}
		st.needsRead, st.reading = false, false
		st.input.Tracker = &tracker
		st.prompt, st.board = domain.Prompt(st.input), tracker.Board
		return r.place(ctx, st)
	})
	if err != nil {
		r.log().Warn("orchestrator run not placed", "project", projectID, "err", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.state(projectID); st.run != nil && st.run.ID == id {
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
