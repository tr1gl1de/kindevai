package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Tracker actions (KIN-477): what an agent asks to be done to issues of its project, applied by the Control Plane. Submit
// runs in the event's transaction and only stores and enqueues; HandleTrackerAction (an outbox delivery) reads the issue
// and the repository, decides and hands the accepted writes to the write-back. Nothing is sent from the handler of the
// runner's event.

// TopicTrackerAction delivers one tracker action to its checks.
const TopicTrackerAction = "youtrack.tracker_action"

// Audit kinds of the tracker actions.
const (
	KindTrackerActionApplied  = "integration.tracker_action_applied"
	KindTrackerActionRejected = "integration.tracker_action_rejected"
)

// TrackerRun is the attempt a report came from, as the Control Plane knows it: the step's task, project and repository
// are never read from the report.
type TrackerRun struct {
	TaskID, StepID string
	Fence          int64
	RunnerID       string
	ProjectID      string
	Repository     string // "owner/name" of the step
	// OwnIssue is the task's own YouTrack issue ("" for none). Any other issue of the project needs an evidence commit
	// whose message, as GitHub has it, names that issue.
	OwnIssue string
}

// TrackerOutcome is what became of an action at submission.
type TrackerOutcome struct {
	Index  int
	Key    string
	Status domain.TrackerActionStatus
	Reason string
}

// TrackerActionStore keeps the actions (and reads the project's write-back state map and board schema).
type TrackerActionStore interface {
	// SaveTrackerAction stores an action; false when its key is pending or applied already (a rejected one is replaced).
	SaveTrackerAction(ctx context.Context, rec domain.TrackerActionRecord) (bool, error)
	TrackerAction(ctx context.Context, key string) (domain.TrackerActionRecord, error) // domain.ErrNotFound
	MarkTrackerAction(ctx context.Context, key string, s domain.TrackerActionStatus, reason string, at time.Time) error
	CountTaskTrackerActions(ctx context.Context, taskID string) (int, error) // rejected ones included
	// WaitingTrackerActions lists pending actions awaiting a merge last looked at before the time.
	WaitingTrackerActions(ctx context.Context, before time.Time, limit int) ([]domain.TrackerActionRecord, error)
	StateMap(ctx context.Context, projectID string) (domain.StateMap, error)   // domain.ErrNotFound when unbound
	BoardSync(ctx context.Context, projectID string) (domain.BoardSync, error) // domain.ErrNotFound before a board copy
}

// TrackerIssues reads an issue as YouTrack has it now (BoardIssueSource).
type TrackerIssues interface {
	BoardIssue(ctx context.Context, baseURL string, token domain.Secret, issueID, stateField string) (domain.BoardIssue, error)
}

// CommitEvidence is what GitHub says of an evidence commit: the integration branch looked at, whether it contains the
// commit and (when asked for) the commit's message, at most domain.MaxTrackerCommitMessage bytes.
type CommitEvidence struct {
	Branch   string
	OnBranch bool
	Message  string
}

// CommitChecker reads an evidence commit of a repository of the project (GitHubService).
type CommitChecker interface {
	// CommitEvidence: domain.ErrNotFound when the repository is not one of the project's; domain.ErrNotInstalled when
	// the App cannot read it.
	CommitEvidence(ctx context.Context, projectID, fullName, sha string, withMessage bool) (CommitEvidence, error)
}

// TrackerWriter is the write-back the accepted actions go through (IssueSync): idempotent by key, ordered per issue.
type TrackerWriter interface {
	Comment(ctx context.Context, key, taskID, projectID, issueID, text string) error
	SetState(ctx context.Context, key, taskID, projectID, issueID, field, state string) error
}

// TrackerActions checks and applies tracker actions.
type TrackerActions struct {
	Connection YouTrackConnection
	Store      TrackerActionStore
	Issues     TrackerIssues
	Commits    CommitChecker
	Writer     TrackerWriter
	Outbox     Outbox
	Audit      AuditLog
	Tx         TxRunner
	Now        func() time.Time
}

func (t *TrackerActions) now() time.Time {
	if t.Now == nil {
		return time.Now().UTC()
	}
	return t.Now().UTC()
}

type trackerPayload struct {
	Key string `json:"key"`
}

// Submit takes a report of the run's agent. It runs in the caller's transaction: every new action is stored (rejected
// ones with their reason, audited), the others are enqueued for their checks. An action already stored under the same key
// is not stored or audited again (a pending or applied one reports its state, a rejected one with the same reason
// stays as it is); only a rejected one asked for again with a valid content is checked again. The task stores at most
// domain.MaxTaskTrackerActions actions, rejected ones and refused reports included; past that one record says so.
// Only storage errors are returned.
func (t *TrackerActions) Submit(ctx context.Context, run TrackerRun, raw []byte) ([]TrackerOutcome, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if run.TaskID == "" || run.ProjectID == "" {
		return nil, &domain.ValidationError{Field: "run", Code: "required"}
	}
	shortName, err := t.Connection.YouTrackProjectOf(ctx, run.ProjectID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrNotBound) {
		return nil, err
	}
	count, err := t.Store.CountTaskTrackerActions(ctx, run.TaskID)
	if err != nil {
		return nil, err
	}
	actions, perr := domain.ParseTrackerActions(raw, shortName)
	if perr == nil && shortName == "" {
		perr = &domain.ValidationError{Field: "trackerActions", Code: "not_bound"}
	}
	if perr != nil {
		var ve *domain.ValidationError
		code := "malformed"
		if errors.As(perr, &ve) {
			code = ve.Code
		}
		sum := sha256.Sum256(raw)
		a := domain.TrackerAction{Kind: domain.TrackerReport, Rejected: code}
		o, err := t.take(ctx, run, "tracker/"+run.TaskID+"/report/"+hex.EncodeToString(sum[:12]), a, &count)
		if err != nil {
			return nil, err
		}
		return []TrackerOutcome{o}, nil
	}
	own := strings.ToUpper(run.OwnIssue)
	out := make([]TrackerOutcome, 0, len(actions))
	for _, a := range actions {
		a.Text = redact.Lines(a.Text)
		if a.Rejected == "" && a.Issue != own && a.Commit == "" {
			a.Rejected = "commit_required" // another issue than the task's own: only with a commit that names it
		}
		key := a.Key(run.TaskID)
		if a.Rejected == "duplicate" { // the first of them is taken; the copy is not stored
			out = append(out, TrackerOutcome{Index: a.Index, Key: key, Status: domain.TrackerRejected, Reason: a.Rejected})
			continue
		}
		o, err := t.take(ctx, run, key, a, &count)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// take stores one action (or refused report) unless its key is there already, within the task's bound.
func (t *TrackerActions) take(ctx context.Context, run TrackerRun, key string, a domain.TrackerAction, count *int) (TrackerOutcome, error) {
	o := TrackerOutcome{Index: a.Index, Key: key, Status: domain.TrackerRejected, Reason: a.Rejected}
	old, err := t.Store.TrackerAction(ctx, key)
	found := err == nil
	switch {
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return o, err
	case found && old.Status != domain.TrackerRejected:
		o.Status, o.Reason = old.Status, old.Reason
		return o, nil
	case found && a.Rejected != "" && old.Reason == a.Rejected:
		return o, nil // the same refusal again: nothing new to store or audit
	case !found && *count >= domain.MaxTaskTrackerActions:
		o.Reason = "task_limit"
		lim := domain.TrackerAction{Kind: domain.TrackerReport, Rejected: o.Reason}
		limKey := "tracker/" + run.TaskID + "/limit"
		if _, err := t.Store.TrackerAction(ctx, limKey); err == nil || !errors.Is(err, domain.ErrNotFound) {
			return o, err // said once already
		}
		return o, t.reject(ctx, t.record(run, limKey, lim), o.Reason)
	}
	if !found {
		*count++
	}
	rec := t.record(run, key, a)
	if a.Rejected != "" {
		return o, t.reject(ctx, rec, a.Rejected)
	}
	created, err := t.Store.SaveTrackerAction(ctx, rec)
	if err != nil {
		return o, err
	}
	o.Status, o.Reason = domain.TrackerPending, ""
	if !created {
		return o, nil
	}
	return o, t.enqueue(ctx, key, a.Issue)
}

// enqueue sends an action to its checks. The message has a key of its own: the outbox keeps the first message of a key,
// and an action checked again needs a new one.
func (t *TrackerActions) enqueue(ctx context.Context, key, issue string) error {
	b, err := json.Marshal(trackerPayload{Key: key})
	if err != nil {
		return err
	}
	msgKey := key + "/" + strconv.FormatInt(t.now().UnixNano(), 36)
	if err := t.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicTrackerAction, Key: msgKey,
		Payload: b, OrderingKey: IssueOrderingKey(issue)}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", TopicTrackerAction, err)
	}
	return nil
}

func (t *TrackerActions) record(run TrackerRun, key string, a domain.TrackerAction) domain.TrackerActionRecord {
	now := t.now()
	return domain.TrackerActionRecord{Key: key, TaskID: run.TaskID, StepID: run.StepID, Fence: run.Fence, RunnerID: run.RunnerID,
		ProjectID: run.ProjectID, Repository: run.Repository, OwnIssue: strings.ToUpper(run.OwnIssue), Action: a,
		Status: domain.TrackerPending, CreatedAt: now, UpdatedAt: now}
}

// reject stores the action as rejected with its reason and audits it.
func (t *TrackerActions) reject(ctx context.Context, rec domain.TrackerActionRecord, reason string) error {
	rec.Status, rec.Reason = domain.TrackerRejected, reason
	stored, err := t.Store.SaveTrackerAction(ctx, rec)
	if err != nil || !stored {
		return err // !stored: the same action is pending or applied already; it stands
	}
	return t.audit(ctx, KindTrackerActionRejected, rec, reason, "")
}

func (t *TrackerActions) audit(ctx context.Context, kind string, rec domain.TrackerActionRecord, reason, target string) error {
	a := rec.Action
	d := map[string]string{"task": rec.TaskID, "step": rec.StepID, "fence": strconv.FormatInt(rec.Fence, 10),
		"action": string(a.Kind), "position": strconv.Itoa(a.Index)}
	for k, v := range map[string]string{"issue": a.Issue, "stage": a.Stage, "commit": a.Commit, "reason": reason,
		"state": target, "repository": rec.Repository} {
		if v != "" {
			d[k] = v
		}
	}
	actor := auditapp.System()
	if rec.RunnerID != "" {
		actor = auditapp.Runner(rec.RunnerID, "")
	}
	return t.Audit.Record(ctx, auditapp.Entry{Actor: actor, Kind: kind, ProjectID: rec.ProjectID, Subject: "task:" + rec.TaskID,
		Details: d})
}

// HandleTrackerAction is the outbox handler of TopicTrackerAction: the issue must still be one of the run's project, the
// move one the project allows, the evidence commit on the repository's integration branch. An accepted action becomes
// write-back writes (a comment with the evidence, then the state command) in one transaction; a refused one is marked
// with its reason. Both are audited. Errors that a retry may cure are returned; the action stays pending meanwhile.
func (t *TrackerActions) HandleTrackerAction(ctx context.Context, d messaging.Delivery) error {
	var p trackerPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.Key == "" {
		return messaging.Permanent(errors.New("malformed tracker action payload"))
	}
	rec, err := t.Store.TrackerAction(ctx, p.Key)
	if errors.Is(err, domain.ErrNotFound) {
		return messaging.Permanent(fmt.Errorf("tracker action %s not found", p.Key))
	}
	if err != nil {
		return err
	}
	if rec.Status != domain.TrackerPending {
		return nil // decided by an earlier delivery
	}
	field := "" // of the state to set
	target, branch, reason, err := t.decide(ctx, &rec, &field)
	if err != nil {
		return err
	}
	return t.inTx(ctx, func(ctx context.Context) error {
		if reason == domain.AwaitingMerge {
			if t.now().Sub(rec.CreatedAt) < domain.MaxEvidenceWait {
				// The step's pull request is not merged yet: Recheck sends it again later.
				return t.Store.MarkTrackerAction(ctx, rec.Key, domain.TrackerPending, domain.AwaitingMerge, t.now())
			}
			reason = "commit_not_on_branch"
		}
		if reason != "" && reason != "unchanged" {
			if err := t.Store.MarkTrackerAction(ctx, rec.Key, domain.TrackerRejected, reason, t.now()); err != nil {
				return err
			}
			return t.audit(ctx, KindTrackerActionRejected, rec, reason, "")
		}
		a := rec.Action
		if reason == "" {
			if err := t.Writer.Comment(ctx, rec.Key+"/comment", rec.TaskID, rec.ProjectID, a.Issue,
				domain.TrackerNote(a, rec.TaskID, branch, target)); err != nil {
				return err
			}
			if target != "" {
				if err := t.Writer.SetState(ctx, rec.Key+"/state", rec.TaskID, rec.ProjectID, a.Issue, field, target); err != nil {
					return err
				}
			}
		}
		if err := t.Store.MarkTrackerAction(ctx, rec.Key, domain.TrackerApplied, reason, t.now()); err != nil {
			return err
		}
		return t.audit(ctx, KindTrackerActionApplied, rec, reason, target)
	})
}

// decide runs the delivery's checks. target is the state to set in *field ("" for a comment), branch the integration
// branch the commit is on; reason is why the action is refused ("unchanged": nothing to write). err: retry later.
func (t *TrackerActions) decide(ctx context.Context, rec *domain.TrackerActionRecord, field *string) (target, branch, reason string, err error) {
	a := &rec.Action
	shortName, err := t.Connection.YouTrackProjectOf(ctx, rec.ProjectID)
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrNotBound), err == nil && shortName == "":
		return "", "", "not_bound", nil
	case err != nil:
		return "", "", "", err
	}
	if prefix, _, _ := strings.Cut(a.Issue, "-"); prefix != strings.ToUpper(shortName) {
		return "", "", "other_project", nil // the project was bound to another YouTrack project meanwhile
	}
	set, err := t.Connection.YouTrackSettings(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured), errors.Is(err, domain.ErrSecretNotSet):
		return "", "", "not_configured", nil
	case err != nil:
		return "", "", "", err
	}
	var schema domain.BoardSchema
	if b, err := t.Store.BoardSync(ctx, rec.ProjectID); err == nil && strings.EqualFold(b.ShortName, shortName) {
		schema = b.Schema
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return "", "", "", err
	}
	issue, err := t.Issues.BoardIssue(ctx, set.BaseURL, set.Token, a.Issue, schema.Field)
	if code, err := youTrackRefusal(err, "issue_not_found"); code != "" || err != nil {
		return "", "", code, err
	}
	own, ok := issue.Of(shortName)
	if !ok || own.ID != a.Issue {
		return "", "", "other_project", nil // moved to another project: never written there
	}
	state := ""
	if a.Kind != domain.TrackerComment {
		m, err := t.Store.StateMap(ctx, rec.ProjectID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return "", "", "", err
		}
		state, reason = domain.TrackerTransition(*a, own, m, schema)
		if reason != "" {
			return "", "", reason, nil
		}
		if !domain.Settable(schema.Field, state) {
			return "", "", "stage_format", nil
		}
		target, *field = state, schema.Field
	}
	other := a.Issue != rec.OwnIssue
	if other && a.Commit == "" {
		return "", "", "commit_required", nil
	}
	if a.Commit != "" {
		ev, err := t.Commits.CommitEvidence(ctx, rec.ProjectID, rec.Repository, a.Commit, other)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return "", "", "repository_unknown", nil
		case errors.Is(err, domain.ErrNotInstalled), errors.Is(err, domain.ErrNotConfigured):
			return "", "", "github_unavailable", nil
		case err != nil:
			return "", "", "", err
		case other && !domain.CommitReferences(ev.Message, a.Issue):
			// Another issue than the task's own: the commit itself (as GitHub has it) must name it, e.g. "KIN-12: …".
			return "", "", "commit_not_referencing_issue", nil
		case !ev.OnBranch:
			return "", "", domain.AwaitingMerge, nil
		}
		branch = ev.Branch
	}
	if state != "" {
		a.Stage = state // the audit and the comment name the state as the project spells it
	}
	return target, branch, "", nil
}

// youTrackRefusal turns a YouTrack read failure into a reason a retry cannot cure, or returns the error to retry.
func youTrackRefusal(err error, notFound string) (string, error) {
	var se *StatusError
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, domain.ErrIssueNotFound), errors.Is(err, domain.ErrNotFound):
		return notFound, nil
	case errors.As(err, &se) && (se.Status == 401 || se.Status == 403):
		return "unauthorized", nil
	case errors.As(err, &se) && se.Status == 404:
		return notFound, nil
	case errors.As(err, &se) && se.Permanent(), messaging.IsPermanent(err):
		return "unavailable", nil
	}
	return "", err
}

// HandleDead is the outbox dead-letter hook of TopicTrackerAction: an action whose checks never got through is rejected
// ("dead"), so it does not stay pending for ever; asked for again, it is checked again.
func (t *TrackerActions) HandleDead(ctx context.Context, d messaging.Delivery, _ error) error {
	var p trackerPayload
	if json.Unmarshal(d.Payload, &p) != nil || p.Key == "" {
		return nil
	}
	rec, err := t.Store.TrackerAction(ctx, p.Key)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil || rec.Status != domain.TrackerPending {
		return err
	}
	if err := t.Store.MarkTrackerAction(ctx, rec.Key, domain.TrackerRejected, DeadCode, t.now()); err != nil {
		return err
	}
	return t.audit(ctx, KindTrackerActionRejected, rec, DeadCode, "")
}

// Recheck sends the actions awaiting a merge to their checks again, each at most every domain.TrackerRecheckEvery; one
// asked for longer than domain.MaxEvidenceWait ago is rejected by its next check. It returns how many it sent.
func (t *TrackerActions) Recheck(ctx context.Context) (int, error) {
	waiting, err := t.Store.WaitingTrackerActions(ctx, t.now().Add(-domain.TrackerRecheckEvery), 100)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range waiting {
		err := t.inTx(ctx, func(ctx context.Context) error {
			if err := t.Store.MarkTrackerAction(ctx, rec.Key, domain.TrackerPending, domain.AwaitingMerge, t.now()); err != nil {
				return err
			}
			return t.enqueue(ctx, rec.Key, rec.Action.Issue)
		})
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (t *TrackerActions) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if t.Tx == nil {
		return fn(ctx)
	}
	return t.Tx.InTx(ctx, fn)
}
