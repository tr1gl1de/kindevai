// Package app holds the project orchestrator's use cases (KIN-531): the project chat and the decision on every action
// the model asks for. An action runs only if it is on the allowlist, well formed, within the caller's rights on the
// project and about that project's tasks; every decision is audited. Nothing the model writes is read as a grant.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Audit event kinds of the orchestrator.
const (
	KindActionAccepted = "orchestrator.action_accepted"
	KindActionRejected = "orchestrator.action_rejected"
	KindActionApplied  = "orchestrator.action_applied"
	KindActionFailed   = "orchestrator.action_failed"
)

// MaxRejectedPayload bounds the payload kept of a rejected action, in bytes: a rejected one is the model's (or an
// attacker's) text, so only a prefix is stored and listed; the hash keeps identifying all of it.
const MaxRejectedPayload = 2 << 10

// List bounds.
const (
	DefaultPage = 50
	MaxPage     = 200
)

// Repository stores chats and action decisions; every write runs on the caller's transaction.
type Repository interface {
	// SessionOf returns the project's chat session, creating it on first use.
	SessionOf(ctx context.Context, projectID, newID string, at time.Time) (domain.Session, error)
	AddMessage(ctx context.Context, m domain.Message) (domain.Message, error)
	// Messages returns the project's messages newest first: at most limit, only those with Seq < before (0: from the newest).
	Messages(ctx context.Context, projectID string, before int64, limit int) ([]domain.Message, error)
	AddAction(ctx context.Context, a domain.ActionRecord) (domain.ActionRecord, error)
	SetActionStatus(ctx context.Context, id string, s domain.Status, reason string) error
	// Actions returns the project's action records newest first, like Messages.
	Actions(ctx context.Context, projectID string, before int64, limit int) ([]domain.ActionRecord, error)
}

// AuditLog records audit events in the caller's transaction.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// TxRunner runs fn in one transaction.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Access answers whether a user may use the project's orchestrator: the Owner and the project's admin (the
// projects context's CanManageAI). An unknown project or account is false.
type Access interface {
	CanManage(ctx context.Context, projectID, userID string) (bool, error)
}

// Tasks says which project a task belongs to; domain.ErrNotFound for an unknown id.
type Tasks interface {
	ProjectOf(ctx context.Context, taskID string) (string, error)
}

// Executor carries out an accepted action on the caller's behalf. Optional: without one an accepted action stays
// accepted (a later task wires the executors).
type Executor interface {
	// Execute must be idempotent on actionID: a retry after a crash between running and recording the outcome runs it again.
	Execute(ctx context.Context, actionID, projectID string, actor auth.Principal, a domain.Action) error
}

// Service is the orchestrator's application service.
type Service struct {
	Repo     Repository
	Audit    AuditLog
	Tx       TxRunner
	Access   Access
	Tasks    Tasks
	Executor Executor     // optional
	Logger   *slog.Logger // optional
	Now      func() time.Time
	NewID    func() string
}

func (s *Service) authorize(ctx context.Context, p auth.Principal, projectID string) error {
	ok, err := s.Access.CanManage(ctx, projectID, p.UserID)
	if err != nil {
		return fmt.Errorf("checking access: %w", err)
	}
	if !ok {
		// Not told apart from a project that does not exist: nobody outside learns it is there.
		return domain.ErrNotFound
	}
	return nil
}

// PostMessage appends a user's message to the project's chat.
func (s *Service) PostMessage(ctx context.Context, p auth.Principal, projectID, text string) (domain.Message, error) {
	if err := s.authorize(ctx, p, projectID); err != nil {
		return domain.Message{}, err
	}
	var out domain.Message
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, projectID, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		m, err := domain.NewUserMessage(s.NewID(), sess, p.UserID, text, s.Now())
		if err != nil {
			return err
		}
		out, err = s.Repo.AddMessage(ctx, m)
		return err
	})
	return out, err
}

// AddAssistantMessage appends the model's reply. Trusted: for the orchestrator's own turn runner, not an HTTP route.
func (s *Service) AddAssistantMessage(ctx context.Context, projectID, text string) (domain.Message, error) {
	var out domain.Message
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, projectID, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		m, err := domain.NewUserMessage(s.NewID(), sess, "", text, s.Now())
		if err != nil {
			return err
		}
		m.Role = domain.RoleAssistant
		out, err = s.Repo.AddMessage(ctx, m)
		return err
	})
	return out, err
}

// PostSystem appends a platform message (a finished task's summary) to the project's chat, once per key: a replay
// of the same key posts nothing and is not an error. It writes on the transaction in ctx (the caller's), so the post
// commits or rolls back with what it reports. Trusted: not an HTTP route; text is plain text and is bounded here.
func (s *Service) PostSystem(ctx context.Context, projectID, key, text string) error {
	if key == "" {
		return domain.ErrInvalidMessage
	}
	text = truncate(text, domain.MaxTextLen)
	if text == "" {
		return domain.ErrInvalidMessage
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, projectID, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		_, err = s.Repo.AddMessage(ctx, domain.Message{ID: s.NewID(), SessionID: sess.ID, ProjectID: projectID,
			Role: domain.RoleSystem, Text: text, Key: key, CreatedAt: s.Now()})
		if errors.Is(err, domain.ErrDuplicate) {
			return nil
		}
		return err
	})
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Messages lists the project's chat, newest first; next is the cursor of the following page (0: no more).
func (s *Service) Messages(ctx context.Context, p auth.Principal, projectID string, before int64, limit int) ([]domain.Message, int64, error) {
	if err := s.authorize(ctx, p, projectID); err != nil {
		return nil, 0, err
	}
	limit = clamp(limit)
	list, err := s.Repo.Messages(ctx, projectID, before, limit+1)
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if len(list) > limit {
		list = list[:limit]
		next = list[limit-1].Seq
	}
	return list, next, nil
}

// Actions lists the project's decided actions with their status, newest first, paged like Messages.
func (s *Service) Actions(ctx context.Context, p auth.Principal, projectID string, before int64, limit int) ([]domain.ActionRecord, int64, error) {
	if err := s.authorize(ctx, p, projectID); err != nil {
		return nil, 0, err
	}
	limit = clamp(limit)
	list, err := s.Repo.Actions(ctx, projectID, before, limit+1)
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if len(list) > limit {
		list = list[:limit]
		next = list[limit-1].Seq
	}
	return list, next, nil
}

func clamp(n int) int {
	if n <= 0 {
		return DefaultPage
	}
	return min(n, MaxPage)
}

// Submit decides one raw action (a JSON object the model produced) on behalf of the signed-in caller in a project. The
// decision is stored and audited whatever it is. A rejected action returns its record with Status rejected and a nil
// error, except when the caller may not use the project: that is audited only (no row, no ID) and returns the record
// with domain.ErrNotFound, so a caller can tell it from a stored decision. Any other error is a failure to store or
// audit. The caller's rights come from p alone.
func (s *Service) Submit(ctx context.Context, p auth.Principal, projectID, messageID string, payload []byte) (domain.ActionRecord, error) {
	rec := domain.ActionRecord{
		ProjectID: projectID, MessageID: messageID, Type: "unknown", PayloadHash: domain.PayloadHash(payload),
		Payload: string(payload), ActorID: p.UserID, CreatedAt: s.Now(),
	}
	reject := func(reason string) (domain.ActionRecord, error) {
		rec.Status, rec.Reason = domain.StatusRejected, reason
		rec.Payload = prefix(rec.Payload, MaxRejectedPayload) // the hash identifies the rest
		return s.store(ctx, p, rec, KindActionRejected)
	}

	ok, err := s.Access.CanManage(ctx, projectID, p.UserID)
	if err != nil {
		return domain.ActionRecord{}, fmt.Errorf("checking access: %w", err)
	}
	if !ok {
		// Audit only: the project may not exist or be none of the caller's business, so nothing is stored in it.
		rec.Status, rec.Reason = domain.StatusRejected, domain.ReasonForbidden
		e := s.entry(p, rec, KindActionRejected, rec.Status, rec.Reason)
		e.Subject = "project:" + projectID
		rec.Payload = ""
		if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.Audit.Record(ctx, e) }); err != nil {
			return rec, err
		}
		return rec, domain.ErrNotFound
	}
	act, err := domain.ParseAction(payload)
	if err != nil {
		return reject(domain.ReasonMalformed)
	}
	rec.Type = string(act.Type)
	for _, id := range act.Tasks() {
		pid, err := s.Tasks.ProjectOf(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || err == nil && pid != projectID {
			return reject(domain.ReasonForeignTask) // a missing task is not told apart from another project's
		}
		if err != nil {
			return domain.ActionRecord{}, fmt.Errorf("looking up task: %w", err)
		}
	}
	rec.Status = domain.StatusAccepted
	rec, err = s.store(ctx, p, rec, KindActionAccepted)
	if err != nil || s.Executor == nil {
		return rec, err
	}
	// Run outside the decision's transaction: a slow or failing executor never loses the audit trail.
	status, kind, reason := domain.StatusApplied, KindActionApplied, ""
	if err := s.Executor.Execute(ctx, rec.ID, projectID, p, act); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("orchestrator action failed", "action", rec.ID, "type", rec.Type, "project", projectID, "err", err)
		}
		status, kind, reason = domain.StatusFailed, KindActionFailed, domain.ReasonExecuteFailed
	}
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.SetActionStatus(ctx, rec.ID, status, reason); err != nil {
			return err
		}
		return s.Audit.Record(ctx, s.entry(p, rec, kind, status, reason))
	}); err != nil {
		return domain.ActionRecord{}, err
	}
	rec.Status, rec.Reason = status, reason
	return rec, nil
}

// store saves rec and its audit entry in one transaction.
func (s *Service) store(ctx context.Context, p auth.Principal, rec domain.ActionRecord, kind string) (domain.ActionRecord, error) {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, rec.ProjectID, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		rec.SessionID, rec.ID = sess.ID, s.NewID()
		saved, err := s.Repo.AddAction(ctx, rec)
		if err != nil {
			return err
		}
		rec = saved
		return s.Audit.Record(ctx, s.entry(p, rec, kind, rec.Status, rec.Reason))
	})
	return rec, err
}

func (s *Service) entry(p auth.Principal, rec domain.ActionRecord, kind string, status domain.Status, reason string) auditapp.Entry {
	d := map[string]string{"type": rec.Type, "status": string(status), "payload_hash": rec.PayloadHash}
	if reason != "" {
		d["reason"] = reason
	}
	return auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind, ProjectID: rec.ProjectID,
		Subject: "orchestrator_action:" + rec.ID, Details: d}
}

func prefix(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
