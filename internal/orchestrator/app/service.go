// Package app holds the project orchestrator's use cases (KIN-531): the project chat and the decision on every action
// the model asks for. An action runs only if it is on the allowlist, well formed, within the caller's rights on the
// project and about that project's tasks; every decision is audited. Nothing the model writes is read as a grant.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// Audit event kinds of the orchestrator.
const (
	KindActionAccepted = "orchestrator.action_accepted"
	KindActionRejected = "orchestrator.action_rejected"
	KindActionApplied  = "orchestrator.action_applied"
	KindActionFailed   = "orchestrator.action_failed"
	// KindActionHeld: the action waits for a person's confirmation; Confirmed and Dismissed record that decision.
	KindActionHeld      = "orchestrator.action_held"
	KindActionConfirmed = "orchestrator.action_confirmed"
	KindActionDismissed = "orchestrator.action_dismissed"
	// KindRunStopped: a person stopped the chat's answer (KIN-576).
	KindRunStopped = "orchestrator.run_stopped"
	// KindRunPlaced (KIN-653): a main chat run went to a runner, told of these projects.
	KindRunPlaced = "orchestrator.run_placed"
)

// MaxRejectedPayload bounds the payload kept of a rejected action, in bytes: a rejected one is the model's (or an
// attacker's) text, so only a prefix is stored and listed; the hash keeps identifying all of it.
const MaxRejectedPayload = 2 << 10

// List bounds.
const (
	DefaultPage = 50
	MaxPage     = 200
)

// Repository stores chats and action decisions; every write runs on the caller's transaction. A chat is named by its key:
// a project's id, or domain.MainChat of a person; where this file says "project" of a chat's method, it means that key.
type Repository interface {
	// SessionOf returns the chat's session, creating it on first use.
	SessionOf(ctx context.Context, projectID, newID string, at time.Time) (domain.Session, error)
	AddMessage(ctx context.Context, m domain.Message) (domain.Message, error)
	// MessageByRequestKey finds the author's message of the project that came with key; domain.ErrNotFound.
	MessageByRequestKey(ctx context.Context, projectID, authorID, key string) (domain.Message, error)
	// ForgetRequestKey lets go of a message's request key (past its window).
	ForgetRequestKey(ctx context.Context, messageID string) error
	// Messages returns the project's messages newest first: at most limit, only those with Seq < before (0: from the newest).
	Messages(ctx context.Context, projectID string, before int64, limit int) ([]domain.Message, error)
	// MessagesAfter returns the messages with Seq > after, oldest first, at most limit.
	MessagesAfter(ctx context.Context, projectID string, after int64, limit int) ([]domain.Message, error)
	AddAction(ctx context.Context, a domain.ActionRecord) (domain.ActionRecord, error)
	// SetActionOutcome records how an accepted action ended, with what it reported; domain.ErrConflict when it is not
	// accepted (any more): the first outcome stands.
	SetActionOutcome(ctx context.Context, id string, s domain.Status, reason string, o domain.Outcome) error
	// Action returns one action record; domain.ErrNotFound.
	Action(ctx context.Context, id string) (domain.ActionRecord, error)
	// ClaimAction moves the action from one status to another only if it has the first one; false: it had not.
	ClaimAction(ctx context.Context, id string, from, to domain.Status) (bool, error)
	// ConfirmAction moves a held action to accepted, confirmed by userID at that time; false: it was not waiting.
	ConfirmAction(ctx context.Context, id, userID string, at time.Time) (bool, error)
	// AcceptedActions lists the accepted actions of every project with Seq > after, oldest first, at most limit.
	AcceptedActions(ctx context.Context, after int64, limit int) ([]domain.ActionRecord, error)
	// AnsweredUpTo is the newest chat position any reply of the project answered (0: none).
	AnsweredUpTo(ctx context.Context, projectID string) (int64, error)
	// ProjectsWithUnanswered lists the projects whose chat has user messages past their last answered position.
	ProjectsWithUnanswered(ctx context.Context) ([]string, error)
	// Actions returns the project's action records newest first, like Messages.
	Actions(ctx context.Context, projectID string, before int64, limit int) ([]domain.ActionRecord, error)
}

// AuditLog records audit events in the caller's transaction.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// TxRunner runs fn in one transaction; a nested call joins the outer one.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
	// AtCommit runs apply under mu once the outermost transaction of ctx has committed, never otherwise; mu is held from
	// right before the commit.
	AtCommit(ctx context.Context, mu sync.Locker, apply func())
}

// Access answers whether a user may use the project's orchestrator: the Owner and the project's admin (the
// projects context's CanManageAI). An unknown project or account is false.
type Access interface {
	CanManage(ctx context.Context, projectID, userID string) (bool, error)
}

// Tasks says which project a task belongs to; domain.ErrNotFound for an unknown id.
type Tasks interface {
	ProjectOf(ctx context.Context, taskID string) (string, error)
	// InProject returns the project's tasks with one of these ids or created with one of these request keys, oldest first,
	// with one query; the others are left out.
	InProject(ctx context.Context, projectID string, ids, requestKeys []string) ([]domain.TaskRef, error)
}

// Plans reads a running task's current plan, to show what a proposed one changes (KIN-582); revision 0 when it has none
// that can be revised.
type Plans interface {
	CurrentSteps(ctx context.Context, taskID string) (revision int, steps []domain.Step, err error)
}

// Executor carries out an accepted action on the caller's behalf. Optional: without one an accepted action stays
// accepted (a later task wires the executors).
type Executor interface {
	// Execute must be idempotent on actionID: a retry after a crash between running and recording the outcome runs it again.
	// The outcome is what it reports (ids a reorder skipped...) and the task it created, which a retry returns again and an
	// error keeps; an error may be a *domain.ExecError with the reason to show, and wraps
	// domain.ErrRefused when it is a refusal and not a failure.
	Execute(ctx context.Context, actionID, projectID string, actor auth.Principal, a domain.Action) (domain.Outcome, error)
}

// Service is the orchestrator's application service.
type Service struct {
	// Shutdown ends when the process is stopping: actions under way are cut off then, to be recovered. Optional.
	Shutdown context.Context //nolint:containedctx // the process's lifetime, not a request's
	Repo     Repository
	Audit    AuditLog
	Tx       TxRunner
	Access   Access
	Tasks    Tasks
	Executor Executor // optional
	Plans    Plans    // optional: without it a proposed plan is shown without what it changes
	// Projects (optional) makes the main chat: without it there is none (KIN-652).
	Projects ProjectLister
	Reports  Reports      // optional: without it a message about a report does not say how that stands (KIN-704)
	Board    Board        // optional: the tasks /tasks and /waiting list (commands.go)
	Issues   Issues       // optional: without it a tracker task is shown by its key
	Logger   *slog.Logger // optional
	Now      func() time.Time
	NewID    func() string
	// Attachments, Files and Intake (optional, all three or none) make the chats' files (attachments.go).
	Attachments AttachmentRepository
	Files       FileStore
	Intake      FileIntake

	busyMu sync.Mutex      // a leaf lock: nothing is called under it
	busy   map[string]bool // the actions this process is running (KIN-592)
}

func (s *Service) authorize(ctx context.Context, p auth.Principal, chat string) error {
	_, err := s.reach(ctx, p, chat)
	return err
}

// PostMessage appends a user's message to the project's chat.
func (s *Service) PostMessage(ctx context.Context, p auth.Principal, projectID, text string) (domain.Message, error) {
	m, _, err := s.PostMessageKeyed(ctx, p, projectID, text, "")
	return m, err
}

// PostMessageKeyed is PostMessage with the key of the submission (KIN-580, as KIN-397): while the key is live, the same
// author sending it again in the project gets the first message back (replayed) instead of a second.
func (s *Service) PostMessageKeyed(ctx context.Context, p auth.Principal, projectID, text, key string) (domain.Message, bool, error) {
	return s.post(ctx, p, projectID, text, key, domain.OriginPanel)
}

// PostFromMCP is PostMessageKeyed for the words of an external agent that holds p's token (KIN-702): the run that
// answers them asks a person before every change (a report changes nothing). Only a project's chat takes them.
func (s *Service) PostFromMCP(ctx context.Context, p auth.Principal, projectID, text, key string) (domain.Message, bool, error) {
	if _, main := domain.MainOwner(projectID); main {
		return domain.Message{}, false, domain.ErrNotFound
	}
	return s.post(ctx, p, projectID, text, key, domain.OriginMCP)
}

func (s *Service) post(ctx context.Context, p auth.Principal, projectID, text, key string, origin domain.Origin) (out domain.Message, replayed bool, err error) {
	refs, err := s.reach(ctx, p, projectID)
	if err != nil {
		return domain.Message{}, false, err
	}
	if err := requestkey.Valid(key); err != nil {
		return domain.Message{}, false, err
	}
	// Only what a person typed at the panel can be a command (commands.go): an external agent's "/..." is its text.
	var cmd *commandReply
	if c, ok := domain.ParseCommand(text); ok && origin == domain.OriginPanel {
		if cmd, err = s.command(ctx, p, projectID, refs, c); err != nil {
			return domain.Message{}, false, err
		}
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		replayed = false
		if key != "" {
			before, err := s.Repo.MessageByRequestKey(ctx, projectID, p.UserID, key)
			switch {
			case errors.Is(err, domain.ErrNotFound):
			case err != nil:
				return err
			case requestkey.Live(before.CreatedAt, s.Now()):
				out, replayed = before, true // a command was answered with the first one: it does not run again
				return nil
			default:
				if err := s.Repo.ForgetRequestKey(ctx, before.ID); err != nil {
					return err
				}
			}
		}
		sess, err := s.Repo.SessionOf(ctx, projectID, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		m, err := domain.NewUserMessageWithFiles(s.NewID(), sess, p.UserID, text, sentFiles(ctx), s.Now())
		if err != nil {
			return err
		}
		m.Origin = origin
		m.RequestKey, m.CreatedAt = key, m.CreatedAt.UTC() // as it is read back: a repeat answers the same
		if cmd != nil {
			m.Command = cmd.name
		}
		if out, err = s.Repo.AddMessage(ctx, m); err != nil || cmd == nil {
			return err
		}
		return s.answerCommand(ctx, p, projectID, out, cmd)
	})
	return out, replayed, err
}

// AddAssistantMessage appends the model's reply, which answers the user messages up to answersUpTo (0: it answers none:
// a failure notice). Trusted: for the orchestrator's own turn runner, not an HTTP route.
func (s *Service) AddAssistantMessage(ctx context.Context, projectID, text string, answersUpTo int64) (domain.Message, error) {
	return s.addAssistant(ctx, projectID, text, answersUpTo, domain.Notice{})
}

func (s *Service) addAssistant(ctx context.Context, projectID, text string, answersUpTo int64, n domain.Notice, projects ...string) (domain.Message, error) {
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
		m.Role, m.AnswersUpTo, m.Notice, m.Projects = domain.RoleAssistant, answersUpTo, n, projects
		out, err = s.Repo.AddMessage(ctx, m)
		return err
	})
	return out, err
}

// PostSystem appends a platform message (a finished task's summary) to the chat, once per key: a replay
// of the same key posts nothing and is not an error. It writes on the transaction in ctx (the caller's), so the post
// commits or rolls back with what it reports. n is the same message as data (the zero value: none). Trusted: not an HTTP
// route; text is plain text and is bounded here. projects are the ones it tells of: in a main chat it is withheld from
// whoever no longer manages them.
func (s *Service) PostSystem(ctx context.Context, chat, key, text string, n domain.Notice, projects ...string) error {
	if key == "" {
		return domain.ErrInvalidMessage
	}
	text = truncate(text, domain.MaxTextLen)
	if text == "" {
		return domain.ErrInvalidMessage
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, chat, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		_, err = s.Repo.AddMessage(ctx, domain.Message{ID: s.NewID(), SessionID: sess.ID, ProjectID: sess.ProjectID, OwnerID: sess.OwnerID,
			Role: domain.RoleSystem, Text: text, Key: key, Notice: n, Projects: projects, CreatedAt: s.Now()})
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

// Messages lists the chat, newest first; next is the cursor of the following page (0: no more). In a main chat an answer
// written from a project the person may no longer manage is withheld.
func (s *Service) Messages(ctx context.Context, p auth.Principal, projectID string, before int64, limit int) ([]domain.Message, int64, error) {
	refs, err := s.reach(ctx, p, projectID)
	if err != nil {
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
	withhold(list, refs)
	s.withReports(ctx, p, list)
	s.withAttachments(ctx, list)
	return list, next, nil
}

// MessagesAfter lists the chat after a position, oldest first (0: its newest messages), and whether there are more: later
// ones after a position, earlier ones without.
func (s *Service) MessagesAfter(ctx context.Context, p auth.Principal, projectID string, after int64, limit int) ([]domain.Message, bool, error) {
	if after <= 0 {
		list, next, err := s.Messages(ctx, p, projectID, 0, limit)
		slices.Reverse(list)
		return list, next > 0, err
	}
	refs, err := s.reach(ctx, p, projectID)
	if err != nil {
		return nil, false, err
	}
	limit = clamp(limit)
	list, err := s.Repo.MessagesAfter(ctx, projectID, after, limit+1)
	if err != nil {
		return nil, false, err
	}
	more := len(list) > limit
	list = list[:min(len(list), limit)]
	withhold(list, refs)
	s.withReports(ctx, p, list)
	s.withAttachments(ctx, list)
	return list, more, nil
}

// Actions lists the project's decided actions with their status and tasks, newest first, paged like Messages.
func (s *Service) Actions(ctx context.Context, p auth.Principal, projectID string, before int64, limit int) ([]domain.ActionRecord, int64, error) {
	refs, err := s.reach(ctx, p, projectID)
	if err != nil {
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
	// A card of a project that left the person's reach says nothing more of it.
	list = slices.DeleteFunc(list, func(a domain.ActionRecord) bool { return a.ProjectID != "" && !within([]string{a.ProjectID}, refs) })
	if err := s.enrich(ctx, p, list); err != nil {
		return nil, 0, err
	}
	return list, next, nil
}

// enrich adds to the records what each project knows of its own: the tasks and the tracker tasks they are about.
func (s *Service) enrich(ctx context.Context, p auth.Principal, list []domain.ActionRecord) error {
	if err := s.proposals(ctx, list); err != nil {
		return err
	}
	return byProject(list, func(projectID string, group []domain.ActionRecord) error {
		out, err := s.withTasks(ctx, projectID, group...)
		if err != nil {
			return err
		}
		copy(group, out)
		s.describe(ctx, p, projectID, group)
		return nil
	})
}

// proposals reads what each record would apply, and for a held plan revision what it changes in the current plan.
func (s *Service) proposals(ctx context.Context, recs []domain.ActionRecord) error {
	for i := range recs {
		p, ok := domain.ProposalOf(recs[i].Payload)
		if !ok {
			continue
		}
		if recs[i].Status == domain.StatusPending && recs[i].Type == string(domain.ActionRevisePlan) && s.Plans != nil {
			act, err := domain.ParseAction([]byte(recs[i].Payload))
			if err != nil {
				return err
			}
			rev, cur, err := s.Plans.CurrentSteps(ctx, act.TaskID)
			if errors.Is(err, domain.ErrNotFound) {
				rev, err = 0, nil
			}
			if err != nil {
				return fmt.Errorf("reading the plan of task %s: %w", act.TaskID, err)
			}
			if rev > 0 {
				p.PlanRevision = rev
				p.Steps, p.Removed = domain.DiffPlan(cur, act.Plan)
			}
		}
		recs[i].Proposal = &p
	}
	return nil
}

// withTasks returns the records with their Tasks, read with one lookup for all of them: only what the server finds in the
// project, so an id the model made up or took from another project is never listed.
func (s *Service) withTasks(ctx context.Context, projectID string, recs ...domain.ActionRecord) ([]domain.ActionRecord, error) {
	named := map[string][]string{} // by action id
	var ids, keys []string
	seen := map[string]bool{}
	for _, rec := range recs {
		if k := rec.CreatedUnder(); k != "" {
			keys = append(keys, k)
		}
		named[rec.ID] = rec.TaskIDs()
		for _, id := range named[rec.ID] {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 && len(keys) == 0 {
		return recs, nil
	}
	refs, err := s.Tasks.InProject(ctx, projectID, ids, keys)
	if err != nil {
		return nil, fmt.Errorf("looking up the actions' tasks: %w", err)
	}
	byID, byKey := make(map[string]domain.TaskRef, len(refs)), map[string]domain.TaskRef{}
	for _, r := range refs {
		byID[r.ID] = r
		if _, taken := byKey[r.RequestKey]; !taken && r.RequestKey != "" {
			byKey[r.RequestKey] = r
		}
	}
	out := make([]domain.ActionRecord, 0, len(recs))
	for _, rec := range recs {
		if r, ok := byKey[rec.CreatedUnder()]; ok {
			rec.Tasks = append(rec.Tasks, r)
		}
		for _, id := range named[rec.ID] {
			if r, ok := byID[id]; ok {
				rec.Tasks = append(rec.Tasks, r)
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// decided adds the tasks to a record a person just decided. The decision stands whatever the lookup says, so its failure
// is only logged.
func (s *Service) decided(ctx context.Context, p auth.Principal, rec domain.ActionRecord, err error) (domain.ActionRecord, error) {
	if err != nil {
		return rec, err
	}
	out := []domain.ActionRecord{rec}
	if err := s.enrich(ctx, p, out); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("orchestrator action's tasks not read", "action", rec.ID, "err", err)
		}
		return rec, nil
	}
	return out[0], nil
}

func clamp(n int) int {
	if n <= 0 {
		return DefaultPage
	}
	return min(n, MaxPage)
}

// Verdict is a policy's decision on a well-formed action of an allowed project.
type Verdict int

// Verdicts: Run it now, Hold it for a person's confirmation, Reject it (with the reason).
const (
	VerdictRun Verdict = iota
	VerdictHold
	VerdictReject
)

// Policy decides, before an accepted action runs, whether it runs on its own. The model's output only ever reaches
// Submit through one: it is where destructive or unnamed actions are held for a tap (KIN-539). It may rewrite the action
// it lets run (KIN-562: an auto-created task gets the server-derived title and body).
type Policy func(*domain.Action) (Verdict, string)

// Submit is SubmitWith with every well-formed action run at once: for callers whose input is trusted.
func (s *Service) Submit(ctx context.Context, p auth.Principal, projectID, messageID string, payload []byte) (domain.ActionRecord, error) {
	return s.SubmitWith(ctx, p, projectID, messageID, payload, nil)
}

// SubmitWith decides one raw action (a JSON object the model produced) on behalf of the signed-in caller in a project's
// chat.
func (s *Service) SubmitWith(ctx context.Context, p auth.Principal, projectID, messageID string, payload []byte, policy Policy) (domain.ActionRecord, error) {
	return s.SubmitIn(ctx, p, projectID, projectID, messageID, payload, policy)
}

// SubmitIn decides one raw action asked in chat and meant for projectID (a project's chat: the two are the same). The
// decision is stored and audited whatever it is. A rejected action returns its record with Status rejected and a nil
// error, except when the caller may not use the chat: that is audited only (no row, no ID) and returns the record with
// domain.ErrNotFound, so a caller can tell it from a stored decision. Any other error is a failure to store or audit. The
// caller's rights come from p alone, and are checked in the project the action acts in: a main chat's action for a project
// outside them is refused. A held action is stored as pending_confirmation and runs only through Confirm.
func (s *Service) SubmitIn(ctx context.Context, p auth.Principal, chat, projectID, messageID string, payload []byte, policy Policy) (domain.ActionRecord, error) {
	owner, main := domain.MainOwner(chat)
	rec := domain.ActionRecord{
		ProjectID: projectID, OwnerID: owner, MessageID: messageID, Type: "unknown", PayloadHash: domain.PayloadHash(payload),
		Payload: string(payload), ActorID: p.UserID, CreatedAt: s.Now(),
	}
	reject := func(reason string) (domain.ActionRecord, error) {
		rec.Status, rec.Reason = domain.StatusRejected, reason
		rec.Payload = prefix(rec.Payload, MaxRejectedPayload) // the hash identifies the rest
		return s.store(ctx, p, rec, KindActionRejected)
	}

	var ok bool
	var err error
	if projectID != "" && (!main || owner == p.UserID) {
		if ok, err = s.Access.CanManage(ctx, projectID, p.UserID); err != nil {
			return domain.ActionRecord{}, fmt.Errorf("checking access: %w", err)
		}
	}
	if !ok {
		if main {
			if err := s.authorize(ctx, p, chat); err == nil {
				return s.refuseOutside(ctx, p, rec, payload)
			} else if !errors.Is(err, domain.ErrNotFound) {
				return domain.ActionRecord{}, err
			}
		}
		// Audit only: the project may not exist or be none of the caller's business, so nothing is stored in it.
		return s.refuseForbidden(ctx, p, rec)
	}
	act, err := domain.ParseAction(payload)
	if err != nil {
		return reject(domain.ReasonMalformed)
	}
	rec.Type = string(act.Type)
	if err := s.sameProject(ctx, projectID, act); err != nil {
		if errors.Is(err, errForeign) {
			return reject(domain.ReasonForeignTask) // a missing task is not told apart from another project's
		}
		return domain.ActionRecord{}, err
	}
	if policy != nil {
		before := act
		switch v, why := policy(&act); v {
		case VerdictReject:
			return reject(why)
		case VerdictHold:
			rec.Status, rec.Reason = domain.StatusPending, domain.ReasonNeedsConfirm
			return s.store(ctx, p, rec, KindActionHeld)
		}
		if act.Title != before.Title || act.Text != before.Text || act.Start != before.Start {
			// What runs is not what the model wrote: record the executed action, and the model's next to it.
			rec.ModelHash, rec.ModelPayload = rec.PayloadHash, prefix(rec.Payload, MaxRejectedPayload)
			run := act.Encode()
			rec.Payload, rec.PayloadHash = string(run), domain.PayloadHash(run)
		}
	}
	rec.Status, rec.ID = domain.StatusAccepted, s.NewID()
	if !act.Type.Tracker() || deferredOf(ctx) == nil {
		s.begin(rec.ID)
		defer s.end(rec.ID)
	}
	d := deferredOf(ctx)
	rec, err = s.store(ctx, p, rec, KindActionAccepted)
	if err == nil && s.Executor != nil && d != nil && act.Type.Tracker() {
		s.begin(rec.ID) // held until the deferred run ends, so the recovery leaves it alone
		accepted := rec
		d.run = append(d.run, func() {
			defer s.end(accepted.ID)
			if _, err := s.run(context.Background(), p, accepted, act); err != nil && s.Logger != nil {
				s.Logger.Warn("orchestrator action's outcome not stored", "action", accepted.ID, "err", err)
			}
		})
		return rec, nil
	}
	if err != nil || s.Executor == nil {
		return rec, err
	}
	return s.run(ctx, p, rec, act)
}

var errForeign = errors.New("task of another project")

// sameProject checks that every task the action names belongs to the project.
func (s *Service) sameProject(ctx context.Context, projectID string, act domain.Action) error {
	for _, id := range act.Tasks() {
		pid, err := s.Tasks.ProjectOf(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || err == nil && pid != projectID {
			return errForeign
		}
		if err != nil {
			return fmt.Errorf("looking up task: %w", err)
		}
	}
	return nil
}

// run executes an accepted action as p and records the outcome. It runs outside any decision transaction: a slow or
// failing executor never loses the audit trail. Once started it does not stop with the caller: a client that disconnects
// must not leave the action accepted with its outcome lost.
func (s *Service) run(ctx context.Context, p auth.Principal, rec domain.ActionRecord, act domain.Action) (domain.ActionRecord, error) {
	status, kind, reason := domain.StatusApplied, KindActionApplied, ""
	if s.stopping() {
		return rec, nil // stays accepted; the recovery runs it after the restart
	}
	out, err := s.execute(ctx, p, rec, act)
	if errors.Is(err, domain.ErrQueued) || err != nil && s.stopping() { // cut off: what became of it is not known
		return rec, nil // stays accepted; the recovery looks at it again
	}
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("orchestrator action failed", "action", rec.ID, "type", rec.Type, "project", rec.ProjectID, "err", err)
		}
		status, kind, reason = domain.StatusFailed, KindActionFailed, domain.ReasonExecuteFailed
		var ee *domain.ExecError
		if errors.As(err, &ee) && ee.Reason != "" {
			reason = ee.Reason
		}
	}
	done, err := s.record(ctx, rec, status, reason, out, s.entry(p, rec, kind, status, reason))
	if err == nil && status == domain.StatusApplied {
		s.startCreated(ctx, p, done, act, out.Text)
	}
	return done, err
}

// stopping reports that the process is shutting down.
func (s *Service) stopping() bool { return s.Shutdown != nil && s.Shutdown.Err() != nil }

// untilShutdown ends ctx when the process shuts down, so that waiting for what is under way does not hold it up.
func (s *Service) untilShutdown(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if s.Shutdown == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(s.Shutdown, cancel)
	return ctx, func() { stop(); cancel() }
}

// execute runs the action within ExecuteTimeout, whatever becomes of the caller.
func (s *Service) execute(ctx context.Context, p auth.Principal, rec domain.ActionRecord, act domain.Action) (domain.Outcome, error) {
	ctx, stop := s.untilShutdown(context.WithoutCancel(ctx))
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, ExecuteTimeout)
	defer cancel()
	if rec.ConfirmedBy != "" {
		ctx = context.WithValue(ctx, confirmedKey{}, true)
	}
	out, err := s.Executor.Execute(ctx, rec.ID, rec.ProjectID, p, act)
	out.Text = prefix(out.Text, MaxResult)
	return out, err
}

// record stores the outcome of an accepted action with its audit entries, whatever becomes of the caller. An action that has
// an outcome already keeps it and is returned as stored.
func (s *Service) record(ctx context.Context, rec domain.ActionRecord, status domain.Status, reason string, out domain.Outcome,
	entries ...auditapp.Entry) (domain.ActionRecord, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout) // its own time: an execution that used all of its is recorded too
	defer cancel()
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.SetActionOutcome(ctx, rec.ID, status, reason, out); err != nil {
			return err
		}
		for _, e := range entries {
			if err := s.Audit.Record(ctx, e); err != nil {
				return err
			}
		}
		return nil
	}); errors.Is(err, domain.ErrConflict) {
		// Closed meanwhile: a late result does not reopen it.
		if s.Logger != nil {
			s.Logger.Warn("orchestrator action ended after it was closed", "action", rec.ID, "type", rec.Type, "status", status)
		}
		return s.Repo.Action(ctx, rec.ID)
	} else if err != nil {
		return domain.ActionRecord{}, err
	}
	rec.Status, rec.Reason, rec.Result, rec.TaskID = status, reason, out.Text, out.TaskID
	return rec, nil
}

// Time limits of running an action and of recording it.
const (
	ExecuteTimeout = time.Minute
	storeTimeout   = 15 * time.Second
)

// MaxResult bounds the text an executed action reports.
const MaxResult = 1 << 10

// Seen is what the confirming person was shown (KIN-582): the payload and, for a plan revision, the revision it was
// compared with.
type Seen struct {
	PayloadHash  string
	PlanRevision int
}

// Confirm runs a held action on the confirming person's authority: the same checks as Submit (rights, the project's tasks),
// then the executor with p as the actor, never the model or the message's author. Domain.ErrNotFound for an unknown action
// or a project p may not use; domain.ErrConflict when it is not waiting (decided already, by another device too). It is bound to what was shown:
// domain.ErrChanged, with nothing decided, when that is not what would be applied now.
func (s *Service) Confirm(ctx context.Context, p auth.Principal, projectID, actionID string, seen Seen) (domain.ActionRecord, error) { // projectID: the chat
	rec, err := s.confirm(ctx, p, projectID, actionID, seen)
	return s.decided(ctx, p, rec, err)
}

func (s *Service) confirm(ctx context.Context, p auth.Principal, projectID, actionID string, seen Seen) (domain.ActionRecord, error) {
	rec, err := s.heldAction(ctx, p, projectID, actionID)
	if err != nil {
		return domain.ActionRecord{}, err
	}
	act, perr := domain.ParseAction([]byte(rec.Payload))
	if seen.PayloadHash != rec.PayloadHash {
		return domain.ActionRecord{}, domain.ErrChanged
	}
	if perr == nil && act.Type == domain.ActionRevisePlan && s.Plans != nil {
		rev, _, err := s.Plans.CurrentSteps(ctx, act.TaskID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.ActionRecord{}, fmt.Errorf("reading the plan of task %s: %w", act.TaskID, err)
		}
		if rev != seen.PlanRevision {
			return domain.ActionRecord{}, domain.ErrChanged
		}
		act.BaseRevision = rev // a revision made since is refused when it is applied
	}
	// Nothing claims the action a second time, so from here on the decision is carried through even if the client is gone.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if !s.begin(rec.ID) {
		return domain.ActionRecord{}, domain.ErrConflict
	}
	defer s.end(rec.ID)
	at := s.Now()
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		claimed, err := s.Repo.ConfirmAction(ctx, rec.ID, p.UserID, at)
		if err != nil {
			return err
		}
		if !claimed {
			return domain.ErrConflict
		}
		return s.Audit.Record(ctx, s.entry(p, rec, KindActionConfirmed, domain.StatusAccepted, ""))
	}); err != nil {
		return domain.ActionRecord{}, err
	}
	rec.Status, rec.ConfirmedBy, rec.ConfirmedAt = domain.StatusAccepted, p.UserID, at
	if perr == nil && act.Choice {
		if err := s.dropOtherChoices(ctx, p, rec); err != nil && s.Logger != nil {
			s.Logger.Warn("orchestrator: the other choices not dismissed", "action", rec.ID, "err", err)
		}
	}
	serr := s.sameProject(ctx, rec.ProjectID, act)
	if perr != nil || serr != nil && errors.Is(serr, errForeign) {
		reason := domain.ReasonMalformed
		if perr == nil {
			reason = domain.ReasonForeignTask
		}
		return s.finish(ctx, p, rec, domain.StatusRejected, KindActionRejected, reason)
	}
	if serr != nil {
		return domain.ActionRecord{}, serr
	}
	if s.Executor == nil {
		return rec, nil
	}
	return s.run(ctx, p, rec, act)
}

// Dismiss drops a held action: nothing runs.
func (s *Service) Dismiss(ctx context.Context, p auth.Principal, projectID, actionID string) (domain.ActionRecord, error) {
	rec, err := s.heldAction(ctx, p, projectID, actionID)
	if err != nil {
		return domain.ActionRecord{}, err
	}
	claimed, err := s.Repo.ClaimAction(ctx, rec.ID, domain.StatusPending, domain.StatusDismissed)
	if err != nil {
		return domain.ActionRecord{}, err
	}
	if !claimed {
		return domain.ActionRecord{}, domain.ErrConflict
	}
	rec.Status = domain.StatusDismissed
	return s.decided(ctx, p, rec, s.Audit1(ctx, p, rec, KindActionDismissed, domain.StatusDismissed, ""))
}

func (s *Service) heldAction(ctx context.Context, p auth.Principal, chat, actionID string) (domain.ActionRecord, error) {
	refs, err := s.reach(ctx, p, chat)
	if err != nil {
		return domain.ActionRecord{}, err
	}
	rec, err := s.Repo.Action(ctx, actionID)
	if err != nil {
		return domain.ActionRecord{}, err
	}
	if rec.Chat() != chat || rec.ProjectID != "" && !within([]string{rec.ProjectID}, refs) {
		return domain.ActionRecord{}, domain.ErrNotFound
	}
	if rec.Status != domain.StatusPending {
		return domain.ActionRecord{}, domain.ErrConflict
	}
	return rec, nil
}

// Audit1 records one audit entry about rec in its own transaction.
func (s *Service) Audit1(ctx context.Context, p auth.Principal, rec domain.ActionRecord, kind string, st domain.Status, reason string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error { return s.Audit.Record(ctx, s.entry(p, rec, kind, st, reason)) })
}

// finish records a terminal status decided without running (a held action that no longer fits).
func (s *Service) finish(ctx context.Context, p auth.Principal, rec domain.ActionRecord, st domain.Status, kind, reason string) (domain.ActionRecord, error) {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.SetActionOutcome(ctx, rec.ID, st, reason, domain.Outcome{}); err != nil {
			return err
		}
		return s.Audit.Record(ctx, s.entry(p, rec, kind, st, reason))
	})
	rec.Status, rec.Reason = st, reason
	return rec, err
}

// guardKey carries a check run inside the transaction that stores a decision, before it is stored (KIN-665).
type guardKey struct{}

// store saves rec (under a new id unless it has one) and its audit entry in one transaction.
func (s *Service) store(ctx context.Context, p auth.Principal, rec domain.ActionRecord, kind string) (domain.ActionRecord, error) {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, rec.Chat(), s.NewID(), s.Now())
		if err != nil {
			return err
		}
		if rec.SessionID = sess.ID; rec.ID == "" {
			rec.ID = s.NewID()
		}
		if guard, ok := ctx.Value(guardKey{}).(func(domain.ActionRecord) error); ok {
			if err := guard(rec); err != nil {
				return err
			}
		}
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
	if rec.OwnerID != "" {
		d["chat"] = "main"
	}
	if rec.ModelHash != "" {
		d["model_payload_hash"], d["model_payload"] = rec.ModelHash, rec.ModelPayload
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
