package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// "Run with agent" (KIN-242, RFC KB KIN-A-34 §3.5, owner decisions §12-5/6/7): whoever may start agents in the project
// (the projects context's CanStartAgent: the Owner, its admins and, where allowed, its members, KIN-384) starts the agent for a local card; the card gets its one workflow task (IssueRef local) and planning starts with the
// current routing (assignee "agent" pins nothing yet, decision 6). A card blocked by a card that is not done does
// not start, unless the Owner overrides it (audited as tracker.run_forced). Moving a card into the project's
// auto-run column starts it the same way when it is assigned to the agent (no override).

var (
	// ErrRunForbidden: the actor sees the project but may not start the agent (or override blockers) (HTTP 403).
	ErrRunForbidden = errors.New("the actor may not run the agent")
	// ErrMemberStartsOff is the ErrRunForbidden of a member whose project does not let members start agents (KIN-384).
	ErrMemberStartsOff = fmt.Errorf("the project does not let its members start agents: %w", ErrRunForbidden)
	// ErrRunActive: the card's workflow task is still active; a card has one task (HTTP 409, retry later).
	ErrRunActive = errors.New("the card's agent task is still active")
	// ErrCardChanged: the card (its fields, comments or files) changed since the person looked at it (KIN-385, HTTP
	// 409): they look again before the agent reads it.
	ErrCardChanged = errors.New("the card changed since it was seen")
	// ErrAgentUnavailable: the workflow's planner is not configured in this process (HTTP 503).
	ErrAgentUnavailable = errors.New("the agent is not available")
)

// Runs starts the agent for local cards.
type Runs struct {
	Repo     AgentStore
	Access   Access
	Audit    AuditLog
	Workflow Workflow
	Now      func() time.Time // nil: time.Now
	// CarryHold gives a card's new task the "ask me on this one" of the task it replaces (KIN-282): what the Owner held
	// stays held when the card runs again. nil: nothing is carried.
	CarryHold func(ctx context.Context, fromTask, toTask string) error
	Tx        interface {
		InTx(ctx context.Context, fn func(ctx context.Context) error) error
	}
}

// StartLimitError: the member started the agent as often as they may for now (HTTP 429).
type StartLimitError struct {
	Limit      int
	RetryAfter time.Duration
}

func (e *StartLimitError) Error() string {
	return fmt.Sprintf("the agent was started %d times within 24 hours", e.Limit)
}

func isStartLimit(err error) bool {
	var e *StartLimitError
	return errors.As(err, &e)
}

// RunResult is what a run started.
type RunResult struct {
	TaskID   string
	IssueKey string
	Forced   bool     // the Owner overrode open blockers
	Blockers []string // the keys of the open blockers the Owner overrode
}

// BlockedError says which cards block the run (domain.ErrBlockedByOpenIssue; HTTP 409 with their keys).
type BlockedError struct{ Keys []string }

func (e *BlockedError) Error() string {
	return domain.ErrBlockedByOpenIssue.Error() + ": " + strings.Join(e.Keys, ", ")
}

func (e *BlockedError) Unwrap() error { return domain.ErrBlockedByOpenIssue }

// Run starts the agent for the card with the key. force: the Owner starts despite open blocked-by cards. seen is
// the card's run version (domain.CardStamp.Token) the person saw; a card that changed since is ErrCardChanged, and ""
// skips the check (callers that show no card).
func (r *Runs) Run(ctx context.Context, actor projects.Actor, key string, force bool, seen string) (RunResult, error) {
	k, err := domain.ParseIssueKey(key)
	if err != nil {
		return RunResult{}, fmt.Errorf("card %q: %w", key, domain.ErrNotFound)
	}
	var out RunResult
	err = r.Tx.InTx(ctx, func(ctx context.Context) error {
		st, err := r.Repo.SettingsByKey(ctx, k.Key)
		if err != nil {
			return err
		}
		a, err := r.Access.Access(ctx, actor, st.ProjectID)
		if err != nil {
			return err
		}
		switch {
		case !a.CanView():
			return domain.ErrNotFound
		case !a.CanStartAgent():
			return ErrMemberStartsOff
		case st.Provider != domain.ProviderLocal:
			return domain.ErrNotLocalTracker
		}
		card, err := r.Repo.IssueByNumber(ctx, st.ProjectID, k.Number)
		if err != nil {
			return err
		}
		if seen != "" {
			stamp, err := r.Repo.CardStamp(ctx, card.ID)
			if err != nil {
				return err
			}
			if stamp.Token() != seen {
				return ErrCardChanged
			}
		}
		blockers, err := r.openBlockers(ctx, st.Key, card.ID)
		if err != nil {
			return err
		}
		if len(blockers) > 0 {
			if !force {
				return &BlockedError{Keys: blockers}
			}
			if !actor.Owner {
				return ErrRunForbidden
			}
		}
		taskID, err := r.start(ctx, RunRequest{ProjectID: st.ProjectID, IssueID: card.ID,
			IssueKey: k.String(), Title: card.Title, Repository: card.Repository, Actor: actor, Force: force && len(blockers) > 0})
		if err != nil {
			return err
		}
		out = RunResult{TaskID: taskID, IssueKey: k.String(), Forced: len(blockers) > 0, Blockers: blockers}
		how := ""
		if out.Forced {
			how = domain.RunForced
		}
		if err := r.started(ctx, actor, card.ID, taskID, how); err != nil {
			return err
		}
		details := map[string]string{"issue": k.String(), "task": taskID}
		if out.Forced {
			details["blockers"] = strings.Join(blockers, ",")
			if err := r.record(ctx, actor, KindRunForced, st.ProjectID, card.ID, details); err != nil {
				return err
			}
		}
		return r.record(ctx, actor, KindRunStarted, st.ProjectID, card.ID, details)
	})
	return out, err
}

// AutoRun starts the agent for a card just moved into a column, if that is the project's auto-run column, the
// card is assigned to the agent, the mover may run the agent and no open card blocks it. It reports whether it
// started; a card whose task is already active, or a process without the planner, leaves the move standing
// without a run. Call it in the move's transaction.
func (r *Runs) AutoRun(ctx context.Context, actor projects.Actor, st domain.Settings, card domain.Issue) error {
	_, _, err := r.autoRun(ctx, actor, st, card)
	return err
}

// autoRun is AutoRun reporting the started task.
func (r *Runs) autoRun(ctx context.Context, actor projects.Actor, st domain.Settings, card domain.Issue) (string, bool, error) {
	if st.Provider != domain.ProviderLocal || st.AutoRunColumnID == "" || card.ColumnID != st.AutoRunColumnID ||
		!card.Assignee.IsAgent() {
		return "", false, nil
	}
	a, err := r.Access.Access(ctx, actor, st.ProjectID)
	if err != nil || !a.CanStartAgent() {
		return "", false, err
	}
	blockers, err := r.openBlockers(ctx, st.Key, card.ID)
	if err != nil || len(blockers) > 0 {
		return "", false, err
	}
	tasks, err := r.Workflow.Tasks(ctx, []string{card.ID})
	if err != nil {
		return "", false, err
	}
	if t, ok := tasks[card.ID]; ok && !terminalTaskState(t.State) {
		return "", false, nil
	}
	key := card.Key(st.Key).String()
	taskID, err := r.start(ctx, RunRequest{ProjectID: st.ProjectID, IssueID: card.ID, IssueKey: key,
		Title: card.Title, Repository: card.Repository, Actor: actor})
	if errors.Is(err, ErrAgentUnavailable) || errors.Is(err, ErrRunActive) || isStartLimit(err) {
		return "", false, nil // the move stands; the card just does not start
	}
	if err != nil {
		return "", false, err
	}
	if err := r.started(ctx, actor, card.ID, taskID, domain.RunAuto); err != nil {
		return "", false, err
	}
	return taskID, true, r.record(ctx, actor, KindRunStarted, st.ProjectID, card.ID,
		map[string]string{"issue": key, "task": taskID, "trigger": "auto_run_column"})
}

// start starts the card's task and carries the hold of the one it replaces, in the caller's transaction: a new task
// never works for a moment without it.
func (r *Runs) start(ctx context.Context, req RunRequest) (string, error) {
	var last string
	if r.CarryHold != nil {
		tasks, err := r.Workflow.Tasks(ctx, []string{req.IssueID})
		if err != nil {
			return "", err
		}
		last = tasks[req.IssueID].TaskID
	}
	id, err := r.Workflow.StartForIssue(ctx, req)
	if err != nil || last == "" || last == id {
		return id, err
	}
	return id, r.CarryHold(ctx, last, id)
}

// started writes the run to the card's history, which keeps the task reachable after a later run takes the card.
func (r *Runs) started(ctx context.Context, actor projects.Actor, cardID, taskID, how string) error {
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	return r.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: cardID, At: now().UTC(), Actor: actorRef(actor),
		Field: domain.EventRun, Old: how, New: taskID}})
}

// terminalTaskState: the workflow states a card's task ends in (a new run may follow).
func terminalTaskState(s string) bool { return s == "COMPLETED" || s == "FAILED" || s == "CANCELLED" }

// openBlockers lists the keys of the cards that block the card and are not in a done column.
func (r *Runs) openBlockers(ctx context.Context, key domain.Key, cardID string) ([]string, error) {
	open, err := r.Repo.OpenBlockers(ctx, []string{cardID})
	if err != nil || len(open[cardID]) == 0 {
		return nil, err
	}
	cards, err := r.Repo.IssuesByIDs(ctx, open[cardID])
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(cards))
	for _, c := range cards {
		keys = append(keys, c.Key(key).String())
	}
	if len(keys) == 0 { // the blockers vanished between the two reads: still report them by id
		keys = append(keys, open[cardID]...)
	}
	return keys, nil
}

func (r *Runs) record(ctx context.Context, actor projects.Actor, kind, projectID, cardID string, details map[string]string) error {
	if r.Audit == nil {
		return nil
	}
	return r.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(actor.UserID, actor.Login), Kind: kind,
		ProjectID: projectID, Subject: "issue:" + cardID, Details: details})
}
