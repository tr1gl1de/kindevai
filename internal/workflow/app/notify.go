package app

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Task lifecycle notifications (KIN-62, KIN-144): the events the TaskNotifier is told about.

// TaskEventKind is what happened to a task.
type TaskEventKind string

const (
	EventCompleted        TaskEventKind = "completed"         // COMPLETED without a merge
	EventFailed           TaskEventKind = "failed"            // FAILED
	EventPROpened         TaskEventKind = "pr_opened"         // a pull request into dev was opened (KIN-36)
	EventMerged           TaskEventKind = "merged"            // the change set merged into dev completed the task (KIN-37)
	EventAwaitingApproval TaskEventKind = "awaiting_approval" // a plan revision waits for review (AWAITING_APPROVAL)
	EventPlanAnswer       TaskEventKind = "plan_answer"       // the AI answered in the plan chat (KIN-43)
	EventBlocked          TaskEventKind = "blocked"           // the task entered BLOCKED
	EventReleasePR        TaskEventKind = "release_pr"        // the pull request into main/master carries the merge (KIN-292)
	EventReleasePRFailed  TaskEventKind = "release_pr_failed" // … could not be opened
	EventArtifacts        TaskEventKind = "artifacts"         // the agent returned files (KIN-131…134)
	// KIN-389: the agent resolved a merge conflict with the integration branch (Count/Names: the files, PullRequest),
	// or stopped and asks a person (Reason: the ConflictStop… code).
	EventConflictResolved TaskEventKind = "conflict_resolved"
	EventConflictStopped  TaskEventKind = "conflict_stopped"
	// EventDecision: the agent asked for a decision and the step waits for the owner (KIN-482; Seq: the request's id,
	// Question: the agent's question).
	EventDecision TaskEventKind = "decision"
)

// TaskEvent is one lifecycle event: numbers and codes only, never CLI output or other free text, except the summary
// of a finished task (KIN-390) and the question of a decision request (KIN-482): the agent's own words for the person,
// bounded and sent only as plain text.
type TaskEvent struct {
	Kind TaskEventKind
	// Seq makes the event unique for its task and kind (an aggregate version, a revision, a PR, an answer id): the
	// notification key is task/<id>/<kind>/<seq>, so a repeated use case announces nothing twice.
	Seq          string
	PullRequest  int
	Base         string // release_pr: main or master
	Revision     int
	Reason       string   // blocked: the reason category (runner, network, cli_limit, ci, approval, agent)
	Count        int      // artifacts
	Names        []string // artifacts: file names
	Auto         []string // merged: what the platform did without asking (KIN-291: start, merge, merge_without_ci)
	Artifacts    []string // artifacts: their ids, in the order of Names (KIN-134: the bot sends the files)
	Participants []string // plan_answer: the discussion's participants not on its page (the only recipients); decision:
	// besides the managers, the creator who may answer (KIN-482)
	Summary string // completed, merged: domain.Execution.HumanSummary (untrusted, at most domain.MaxSummary)
	// Unchecked are the merged pull requests somebody merged on GitHub at another commit than the checked one (KIN-611).
	Unchecked []UncheckedMerge
	Question  string          // decision: the agent's question (untrusted plain text, at most domain.MaxDecisionQuestion)
	Decision  *DecisionNotice // decision: the request and whether a chat may answer it (KIN-498)
}

// UncheckedMerge is a pull request the platform checked at one commit and somebody merged at another.
type UncheckedMerge struct {
	PullRequest     int
	Checked, Merged string // commit SHAs
}

// DecisionNotice is the request a decision event is about (KIN-498): its id, its options (the agent's untrusted
// labels) and whether its message may offer them as buttons (domain.DecisionRequest.AnswerableInChat).
type DecisionNotice struct {
	ID      string
	Options []domain.DecisionOption
	InChat  bool
}

func versionSeq(t domain.Task) string { return "v" + strconv.FormatInt(t.Version, 10) }

// notify tells the notifier, if any, then the project chat (finish events only).
func (s *Service) notify(ctx context.Context, t domain.Task, e TaskEvent) error {
	if s.Notifier != nil {
		if err := s.Notifier.TaskEvent(ctx, t, e); err != nil {
			return err
		}
	}
	s.postFinish(ctx, t, e)
	return nil
}

// FinishNote is what the project chat is told about a finished task (KIN-541): codes, a number and the agent's
// untrusted summary; never participants, decisions or other event fields.
type FinishNote struct {
	Kind        TaskEventKind
	Seq         string
	PullRequest int
	Summary     string   // untrusted agent text (completed, merged): render it as plain text, truncated to domain.MaxSummary
	Auto        []string // merged: codes of what the platform did without asking
}

// ChatPoster posts a task's finish summary into the project chat (KIN-541). Contract: the adapter writes with the
// transaction in ctx and is idempotent on the key task/<id>/<kind>/<seq> (a replayed use case posts once); it renders
// the summary as plain text truncated to domain.MaxSummary. The post is best effort: an error is logged and never
// stops the task's transition or its Telegram notice.
type ChatPoster interface {
	PostFinish(ctx context.Context, t domain.Task, n FinishNote) error
}

// postFinish posts the finish events to the chat; a failure is logged, not returned.
func (s *Service) postFinish(ctx context.Context, t domain.Task, e TaskEvent) {
	if s.Chat == nil || !e.Kind.finishes() {
		return
	}
	n := FinishNote{Kind: e.Kind, Seq: e.Seq, PullRequest: e.PullRequest, Summary: e.Summary, Auto: e.Auto}
	if err := s.Chat.PostFinish(ctx, t, n); err != nil && s.Logger != nil {
		s.Logger.Warn("project chat finish summary", "task", t.ID, "kind", string(e.Kind), "err", err)
	}
}

// finishes are the events that end a task's work or hand it to a person: done (completed, merged), failed, and the
// pull request that waits for review.
func (k TaskEventKind) finishes() bool {
	return k == EventCompleted || k == EventMerged || k == EventFailed || k == EventPROpened
}

// lifecycle announces what a task save changed: entering BLOCKED (its reason category only), and a plan revision
// that waits for review (entering AWAITING_APPROVAL, or a new revision while in it).
func (s *Service) lifecycle(ctx context.Context, stored, t domain.Task) error {
	if t.State == domain.TaskBlocked && stored.State != domain.TaskBlocked {
		if err := s.notify(ctx, t, TaskEvent{Kind: EventBlocked, Seq: versionSeq(t), Reason: string(t.BlockReason)}); err != nil {
			return err
		}
	}
	if t.State == domain.TaskAwaitingApproval && (stored.State != domain.TaskAwaitingApproval || stored.PlanRevision != t.PlanRevision) {
		return s.notify(ctx, t, TaskEvent{Kind: EventAwaitingApproval, Seq: "r" + strconv.Itoa(t.PlanRevision),
			Revision: t.PlanRevision})
	}
	return nil
}

// MaxArtifactNames bounds the file names one artifacts event carries.
const MaxArtifactNames = 20

// ArtifactsReturned announces, in the caller's transaction, that an attempt of the task returned files (KIN-144;
// called by the artifact upload, KIN-132): only their count and names reach the chat, and their ids (KIN-134) let
// the Telegram bot send the files to the recipients. key identifies the event; ids are in the order of names.
func (s *Service) ArtifactsReturned(ctx context.Context, taskID, key string, names, ids []string) error {
	if s.Notifier == nil || len(names) == 0 {
		return nil
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return err
	}
	shown := names[:min(len(names), MaxArtifactNames)]
	return s.notify(ctx, t, TaskEvent{Kind: EventArtifacts, Seq: key, Count: len(names), Names: shown,
		Artifacts: ids[:min(len(ids), MaxArtifactNames)]})
}

// ViewerTTL is how long a read of the plan discussion counts as being on its page (the page polls at most every
// 15 s while visible).
const ViewerTTL = 30 * time.Second

// Viewers remembers, in memory, when each user last read each task's plan discussion.
type Viewers struct {
	mu   sync.Mutex
	seen map[[2]string]time.Time
}

// Seen records that user read the task's discussion at now.
func (v *Viewers) Seen(user, taskID string, now time.Time) {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = map[[2]string]time.Time{}
	}
	v.seen[[2]string{user, taskID}] = now
	if len(v.seen) > 10_000 { // forget stale entries
		for k, at := range v.seen {
			if now.Sub(at) > ViewerTTL {
				delete(v.seen, k)
			}
		}
	}
}

// Present reports whether user read the task's discussion within ViewerTTL of now.
func (v *Viewers) Present(user, taskID string, now time.Time) bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	at, ok := v.seen[[2]string{user, taskID}]
	return ok && now.Sub(at) <= ViewerTTL
}
