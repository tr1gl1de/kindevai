package app

import (
	"context"
	"errors"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// Recovery of actions a restart left accepted (KIN-592): the process stopped between accepting an action and recording how
// it ended, so nobody knows whether it ran. An action whose repeat is proven harmless runs again, on the rights the person
// who authorised it has now; every other one is closed as interrupted, for a person to look and decide.

// Audit kinds of the recovery, recorded by the system.
const (
	KindActionRecovered   = "orchestrator.action_recovered"   // it is run again
	KindActionInterrupted = "orchestrator.action_interrupted" // it is closed, its effect unknown
)

// recoverPage is how many accepted actions are read at a time.
const recoverPage = 100

// RecoverActions brings every accepted action this process is not running itself to a final state. An action that could not
// be decided (the database failed) stays accepted and is part of the error: call again. Safe to repeat and to run next to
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
	act, err := domain.ParseAction([]byte(rec.Payload))
	if err != nil {
		return s.closeAction(ctx, rec, KindActionFailed, domain.ReasonMalformed, "")
	}
	userID, known := rec.Authority()
	switch {
	case !known:
		return s.closeAction(ctx, rec, KindActionInterrupted, domain.ReasonInterrupted, "confirmer_unknown")
	case !act.Type.Repeatable():
		return s.closeAction(ctx, rec, KindActionInterrupted, domain.ReasonInterrupted, "not_repeatable")
	case !requestkey.Live(rec.CreatedAt, s.Now().Add(ExecuteTimeout)):
		// What the first try created is at least as young as the row, so while the row is inside the window the key still
		// finds it, to the end of the execution. Past it a repeat could create a second one.
		return s.closeAction(ctx, rec, KindActionInterrupted, domain.ReasonInterrupted, "too_old")
	}
	p, err := actors.Principal(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return s.closeAction(ctx, rec, KindActionFailed, domain.ReasonForbidden, "account_unavailable")
	}
	if err != nil {
		return fmt.Errorf("reading the account: %w", err)
	}
	ok, err := s.Access.CanManage(ctx, rec.ProjectID, p.UserID)
	if err != nil {
		return fmt.Errorf("checking access: %w", err)
	}
	if !ok {
		return s.closeAction(ctx, rec, KindActionFailed, domain.ReasonForbidden, "")
	}
	if err := s.sameProject(ctx, rec.ProjectID, act); errors.Is(err, errForeign) {
		return s.closeAction(ctx, rec, KindActionFailed, domain.ReasonForeignTask, "")
	} else if err != nil {
		return err
	}
	e := s.entry(p, rec, KindActionRecovered, rec.Status, "")
	e.Actor, e.Details["on_behalf_of"] = auditapp.System(), p.UserID
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.Audit.Record(ctx, e) }); err != nil {
		return err
	}
	_, err = s.run(ctx, p, rec, act)
	return err
}

// closeAction ends an accepted action without running it. cause tells the audit log why, where the reason does not.
func (s *Service) closeAction(ctx context.Context, rec domain.ActionRecord, kind, reason, cause string) error {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.SetActionOutcome(ctx, rec.ID, domain.StatusFailed, reason, domain.Outcome{}); err != nil {
			return err
		}
		d := map[string]string{"type": rec.Type, "status": string(domain.StatusFailed), "payload_hash": rec.PayloadHash, "reason": reason}
		if cause != "" {
			d["cause"] = cause
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: kind, ProjectID: rec.ProjectID,
			Subject: "orchestrator_action:" + rec.ID, Details: d})
	})
	if errors.Is(err, domain.ErrConflict) {
		return nil // it has its outcome already
	}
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
