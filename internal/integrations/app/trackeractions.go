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
	CountTaskTrackerActions(ctx context.Context, taskID string) (int, error)
	StateMap(ctx context.Context, projectID string) (domain.StateMap, error)   // domain.ErrNotFound when unbound
	BoardSync(ctx context.Context, projectID string) (domain.BoardSync, error) // domain.ErrNotFound before a board copy
}

// TrackerIssues reads an issue as YouTrack has it now (BoardIssueSource).
type TrackerIssues interface {
	BoardIssue(ctx context.Context, baseURL string, token domain.Secret, issueID, stateField string) (domain.BoardIssue, error)
}

// CommitChecker answers whether the integration branch of a repository of the project contains a commit (GitHubService).
type CommitChecker interface {
	// ContainsCommit returns the branch it looked at. domain.ErrNotFound: the repository is not one of the project's;
	// domain.ErrNotInstalled: the App cannot read it.
	ContainsCommit(ctx context.Context, projectID, fullName, sha string) (branch string, ok bool, err error)
}

// TrackerWriter is the write-back the accepted actions go through (IssueSync): idempotent by key, ordered per issue.
type TrackerWriter interface {
	Comment(ctx context.Context, key, taskID, projectID, issueID, text string) error
	Command(ctx context.Context, key, taskID, projectID, issueID, command string) error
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

// Submit takes a report of the run's agent. It runs in the caller's transaction: every action is stored (rejected ones
// with their reason, audited), the others are enqueued for their checks. An action already pending or applied under the
// same key is left alone, so a report delivered twice does nothing twice. Only storage errors are returned.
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
		key := "tracker/" + run.TaskID + "/report/" + hex.EncodeToString(sum[:12])
		if err := t.reject(ctx, t.record(run, key, a), code); err != nil {
			return nil, err
		}
		return []TrackerOutcome{{Key: key, Status: domain.TrackerRejected, Reason: code}}, nil
	}
	count, err := t.Store.CountTaskTrackerActions(ctx, run.TaskID)
	if err != nil {
		return nil, err
	}
	out := make([]TrackerOutcome, 0, len(actions))
	for _, a := range actions {
		a.Text = redact.Lines(a.Text)
		key := a.Key(run.TaskID)
		rec := t.record(run, key, a)
		if a.Rejected == "" && count >= domain.MaxTaskTrackerActions {
			a.Rejected = "task_limit"
		}
		if a.Rejected != "" {
			if err := t.reject(ctx, rec, a.Rejected); err != nil {
				return nil, err
			}
			out = append(out, TrackerOutcome{Index: a.Index, Key: key, Status: domain.TrackerRejected, Reason: a.Rejected})
			continue
		}
		created, err := t.Store.SaveTrackerAction(ctx, rec)
		if err != nil {
			return nil, err
		}
		out = append(out, TrackerOutcome{Index: a.Index, Key: key, Status: domain.TrackerPending})
		if !created {
			continue
		}
		count++
		b, err := json.Marshal(trackerPayload{Key: key})
		if err != nil {
			return nil, err
		}
		// The message has a key of its own: the outbox keeps the first message of a key, and a rejected action asked for
		// again needs a new one.
		msgKey := key + "/" + strconv.FormatInt(t.now().UnixNano(), 36)
		if err := t.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicTrackerAction, Key: msgKey,
			Payload: b, OrderingKey: IssueOrderingKey(a.Issue)}); err != nil {
			return nil, fmt.Errorf("enqueueing %s: %w", TopicTrackerAction, err)
		}
	}
	return out, nil
}

func (t *TrackerActions) record(run TrackerRun, key string, a domain.TrackerAction) domain.TrackerActionRecord {
	now := t.now()
	return domain.TrackerActionRecord{Key: key, TaskID: run.TaskID, StepID: run.StepID, Fence: run.Fence, RunnerID: run.RunnerID,
		ProjectID: run.ProjectID, Repository: run.Repository, Action: a, Status: domain.TrackerPending, CreatedAt: now, UpdatedAt: now}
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
	target, branch, reason, err := t.decide(ctx, &rec)
	if err != nil {
		return err
	}
	return t.inTx(ctx, func(ctx context.Context) error {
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
				if err := t.Writer.Command(ctx, rec.Key+"/state", rec.TaskID, rec.ProjectID, a.Issue, target); err != nil {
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

// decide runs the delivery's checks. target is the state command to send ("" for a comment), branch the integration
// branch the commit is on; reason is why the action is refused ("unchanged": nothing to write). err: retry later.
func (t *TrackerActions) decide(ctx context.Context, rec *domain.TrackerActionRecord) (target, branch, reason string, err error) {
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
		cmd, ok := domain.StateCommand(schema.Field, state)
		if !ok {
			return "", "", "stage_format", nil
		}
		target = cmd
	}
	if a.Commit != "" {
		b, ok, err := t.Commits.ContainsCommit(ctx, rec.ProjectID, rec.Repository, a.Commit)
		switch {
		case errors.Is(err, domain.ErrNotFound):
			return "", "", "repository_unknown", nil
		case errors.Is(err, domain.ErrNotInstalled), errors.Is(err, domain.ErrNotConfigured):
			return "", "", "github_unavailable", nil
		case err != nil:
			return "", "", "", err
		case !ok:
			return "", "", "commit_not_on_branch", nil
		}
		branch = b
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

func (t *TrackerActions) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if t.Tx == nil {
		return fn(ctx)
	}
	return t.Tx.InTx(ctx, fn)
}
