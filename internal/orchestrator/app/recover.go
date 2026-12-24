package app

import (
	"context"
	"errors"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// Recovery of actions left accepted (KIN-592): the process stopped, or its database failed, between accepting an action and
// recording how it ended, so nobody knows whether it ran. An action whose repeat is proven harmless runs again, on the
// rights the person who authorised it has now; every other one is closed as interrupted, for a person to look and decide.

// Audit kinds of the recovery, recorded by the system.
const (
	KindActionRecovered   = "orchestrator.action_recovered"   // it was run again
	KindActionInterrupted = "orchestrator.action_interrupted" // it is closed, its effect unknown
)

// recoverPage is how many accepted actions are read at a time.
const recoverPage = 100

// RecoverActions brings every accepted action this process is not running itself to a final state. An action that could not
// be decided (the database failed, a try timed out) stays accepted and is part of the error: call again. Safe to repeat and to run next to
// live requests. Without an Executor nothing is decided.
func (s *Service) RecoverActions(ctx context.Context, actors ActorResolver) error {
	if s.Executor == nil {
		return nil
	}
	var errs []error
	for after := int64(0); ; {
		page, err := s.Repo.AcceptedActions(ctx, after, recoverPage)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, a := range page {
			after = a.Seq
			if err := ctx.Err(); err != nil {
				return errors.Join(append(errs, err)...)
			}
			if err := s.recoverAction(ctx, actors, a.ID); err != nil {
				errs = append(errs, fmt.Errorf("action %s: %w", a.ID, err))
			}
		}
		if len(page) < recoverPage {
			return errors.Join(errs...)
		}
	}
}

func (s *Service) recoverAction(ctx context.Context, actors ActorResolver, id string) error {
	if !s.begin(id) {
		return nil // a live request runs it
	}
	defer s.end(id)
	// Read again: a live request may have finished it since the list was read.
	rec, err := s.Repo.Action(ctx, id)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.Status != domain.StatusAccepted {
		return nil
	}
	interrupted := func(cause string) error { return s.interrupt(ctx, rec, cause, nil, "") }
	act, err := domain.ParseAction([]byte(rec.Payload))
	if err != nil {
		return interrupted(domain.ReasonMalformed)
	}
	userID, known := rec.Authority()
	if !known {
		return interrupted("confirmer_unknown")
	}
	if !act.Type.Repeatable() {
		return interrupted("not_repeatable")
	}
	// What the first try created is no older than the action, so while the action is inside the window the key still finds
	// it, to the end of the execution. Past it a repeat could create a second one.
	now := s.Now()
	if at, ok := rec.FirstRunAfter(now); !ok || !requestkey.Live(at, now.Add(ExecuteTimeout)) {
		return interrupted("too_old")
	}
	p, err := actors.Principal(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return interrupted("account_unavailable")
	}
	if err != nil {
		return fmt.Errorf("reading the account: %w", err)
	}
	ok, err := s.Access.CanManage(ctx, rec.ProjectID, p.UserID)
	if err != nil {
		return fmt.Errorf("checking access: %w", err)
	}
	if !ok {
		return interrupted(domain.ReasonForbidden)
	}
	if err := s.sameProject(ctx, rec.ProjectID, act); errors.Is(err, errForeign) {
		return interrupted(domain.ReasonForeignTask)
	} else if err != nil {
		return err
	}
	out, err := s.execute(ctx, p, rec, act)
	if errors.Is(err, domain.ErrQueued) {
		return nil // the tracker has not answered yet: the next pass looks again
	}
	if errors.Is(err, domain.ErrRefused) {
		// The refusal is of this try: the first one may have been let through.
		return s.interrupt(ctx, rec, "refused", err, out.TaskID)
	}
	if err != nil {
		return fmt.Errorf("running it again: %w", err) // the next pass tries, until the window ends
	}
	again := s.entry(p, rec, KindActionRecovered, domain.StatusAccepted, "")
	again.Actor, again.Details["on_behalf_of"] = auditapp.System(), p.UserID
	done, err := s.record(ctx, rec, domain.StatusApplied, "", out, again, s.entry(p, rec, KindActionApplied, domain.StatusApplied, ""))
	if err == nil {
		s.startCreated(ctx, p, done, act, out.Text)
	}
	return err
}

// interrupt closes an accepted action whose effect is not known. The person is told only that, whatever the cause: a
// refusal now says nothing about the first try. The audit log keeps the cause. taskID is the task the action is known to
// have created; "" looks it up by its key.
func (s *Service) interrupt(ctx context.Context, rec domain.ActionRecord, cause string, why error, taskID string) error {
	if key := rec.CreatedUnder(); key != "" && taskID == "" {
		refs, err := s.Tasks.InProject(ctx, rec.ProjectID, nil, []string{key})
		if err != nil {
			return fmt.Errorf("looking up the created task: %w", err)
		}
		if len(refs) > 0 {
			taskID = refs[0].ID
		}
	}
	d := map[string]string{"type": rec.Type, "status": string(domain.StatusFailed), "payload_hash": rec.PayloadHash,
		"reason": domain.ReasonInterrupted, "cause": cause}
	if why != nil {
		d["error"] = why.Error()
	}
	_, err := s.record(ctx, rec, domain.StatusFailed, domain.ReasonInterrupted, domain.Outcome{TaskID: taskID},
		auditapp.Entry{Actor: auditapp.System(), Kind: KindActionInterrupted, ProjectID: rec.ProjectID,
			Subject: "orchestrator_action:" + rec.ID, Details: d})
	return err
}

// begin marks the action as being run by this process; false: it is already. Every path that runs an action takes the mark
// before the action can be seen as accepted, so the recovery never meets one in progress.
func (s *Service) begin(id string) bool {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	if s.busy[id] {
		return false
	}
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	s.busy[id] = true
	return true
}

func (s *Service) end(id string) {
	s.busyMu.Lock()
	defer s.busyMu.Unlock()
	delete(s.busy, id)
}
