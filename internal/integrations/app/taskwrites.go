package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// What an agent may change in a project's tracker (KIN-649): add a task, add a comment, move a task to a stage. Nothing
// is closed or deleted. A write is made under the rights of the person whose words asked for it; to YouTrack it goes
// through the outbox, as the connection's user.

// TopicAgentCreateIssue creates the YouTrack issue a person had an agent add.
const TopicAgentCreateIssue = "youtrack.agent_create"

// Audit kinds of the agents' writes: what was asked for, and what YouTrack did not take afterwards.
const (
	KindAgentTaskCreate  = "integration.tracker_agent_create"
	KindAgentTaskComment = "integration.tracker_agent_comment"
	KindAgentTaskStage   = "integration.tracker_agent_stage"
	KindAgentRefused     = "integration.tracker_agent_refused"
)

// PermissionEditTasks: change the project's cards, as on the board.
const PermissionEditTasks = "issues.edit"

// Bounds of what one call writes.
const (
	maxAgentTitle     = domain.MaxBoardText // runes
	maxAgentWriteText = 14 << 10            // bytes: a description or a comment, with room for who asked
)

var (
	// ErrWritesLimited: too many writes in a short time.
	ErrWritesLimited = errors.New("too many tracker writes, try again shortly")
	// ErrWritesOff: the YouTrack write-back is not running.
	ErrWritesOff = errors.New("writing to youtrack is off")
)

// TaskWriteResult is what became of a write.
type TaskWriteResult struct {
	// Status: applied, queued (the tracker has not answered; asking again tells) or refused (Reason).
	Status domain.AgentWriteStatus `json:"status"`
	Key    string                  `json:"key,omitempty"`   // the task written to, or created
	Stage  string                  `json:"stage,omitempty"` // the stage the task has now
	Reason string                  `json:"reason,omitempty"`
	Detail string                  `json:"detail,omitempty"` // the tracker's own words about a refusal
	// Repeated: this was asked for before; nothing new was written.
	Repeated bool   `json:"repeated,omitempty"`
	Notice   string `json:"notice,omitempty"`
}

// TaskWriter writes to one kind of tracker. It checks the actor's rights itself.
type TaskWriter interface {
	Create(ctx context.Context, actor auth.Principal, projectID, title, description, requestKey string) (key string, err error)
	Comment(ctx context.Context, actor auth.Principal, projectID, key, text string) (string, error)
	// SetStage moves the task and returns the stage as the board names it; moved false: it was there already.
	SetStage(ctx context.Context, actor auth.Principal, projectID, key, stage string) (name string, moved bool, err error)
}

// AgentWriteStore keeps the requests and reads the write-back's outcomes.
type AgentWriteStore interface {
	AgentWrite(ctx context.Context, key string) (domain.AgentWrite, error)                // domain.ErrNotFound
	AgentWriteByWriteKey(ctx context.Context, writeKey string) (domain.AgentWrite, error) // domain.ErrNotFound
	SaveAgentWrite(ctx context.Context, w domain.AgentWrite) error
	IssueWrite(ctx context.Context, key string) (domain.IssueWrite, error) // domain.ErrNotFound
}

// TaskWrites changes the tracker a project uses. Its calls may wait: never call them inside a transaction.
type TaskWrites struct {
	Boards   *Boards
	Movers   Movers
	Store    AgentWriteStore
	Local    TaskWriter
	Articles *ArticleReads
	// Sync, Moves and Issues are the write-back of comments, stages and new issues; nil: YouTrack is read only.
	Sync   *IssueSync
	Moves  *IssueMoves
	Issues *IssueWriter // with Topic TopicAgentCreateIssue
	// Allow bounds the writes of one person; nil: no bound.
	Allow func(userID string) bool
	Wait  time.Duration // how long a call waits for YouTrack; 0: 10s
	// Pause waits between two looks at a write under way; nil: a short sleep.
	Pause func(ctx context.Context) error
}

func (w *TaskWrites) service() *Service { return w.Boards.Integrations }

// admit checks that the actor sees the project and has writes left, and says which tracker it uses.
func (w *TaskWrites) admit(ctx context.Context, actor auth.Principal, projectID string) (youTrack bool, err error) {
	ok, err := w.Boards.Viewers.CanView(ctx, projectID, actor.UserID)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, domain.ErrNotFound
	}
	if w.Allow != nil && !w.Allow(actor.UserID) {
		return false, ErrWritesLimited
	}
	if err := prepare(ctx, w.Local, actor, projectID); err != nil {
		return false, err
	}
	return w.service().usesYouTrack(ctx, projectID)
}

// openForWrite is the board as this person may change it: they see it (the rule of the reads) and may edit its cards.
func (w *TaskWrites) openForWrite(ctx context.Context, actor auth.Principal, projectID string) (opened, error) {
	o, err := w.Boards.open(ctx, actor, projectID)
	if err != nil {
		return o, err
	}
	ok, err := w.Movers.CanEditIssues(ctx, projectID, actor.UserID)
	if err != nil {
		return o, err
	}
	if !ok {
		return o, domain.ErrForbidden
	}
	if w.Sync == nil || w.Moves == nil || w.Issues == nil {
		return o, ErrWritesOff
	}
	return o, nil
}

// issueOf finds the task in the project's copy; one that only some people see is the Owner's.
func (w *TaskWrites) issueOf(ctx context.Context, actor auth.Principal, o opened, key string) (domain.BoardIssue, error) {
	id, err := ownKey(o.status.ShortName, key)
	if err != nil {
		return domain.BoardIssue{}, err
	}
	_, i, err := w.Boards.issue(ctx, actor, o.projectID, id)
	if errors.Is(err, domain.ErrIssueNotFound) {
		// Maybe added a moment ago: have the project read again.
		if herr := w.Boards.Store.HurryBoard(ctx, o.projectID); herr != nil {
			return i, herr
		}
	}
	return i, err
}

// writeText is a text as it may leave here: what a person cannot see is dropped, secrets are masked, too much is refused.
func writeText(field, s string, required bool) (string, error) {
	s = strings.TrimSpace(plaintext.Clean(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")))
	if s == "" && required {
		return "", &domain.ValidationError{Field: field, Code: "required"}
	}
	if len(s) > maxAgentWriteText {
		return "", &domain.ValidationError{Field: field, Code: "too_long"}
	}
	s, _ = agentText(s, 2*maxAgentWriteText)
	return s, nil
}

// attribution tells the tracker's readers who asked: YouTrack only knows the connection's user.
func attribution(login string) string { return "\n\n_Via Kindevai, on behalf of " + login + "._" }

func requestHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// once records a request and runs send for it, unless the same request was made within requestkey.Window and was not
// refused: then the earlier one is returned.
func (w *TaskWrites) once(ctx context.Context, rec domain.AgentWrite,
	send func(ctx context.Context, rec *domain.AgentWrite) error) (domain.AgentWrite, bool, error) {
	repeated := false
	err := w.service().inTx(ctx, func(ctx context.Context) error {
		old, err := w.Store.AgentWrite(ctx, rec.Key)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return err
		case requestkey.Live(old.CreatedAt, w.service().Now()):
			status, _, err := w.outcome(ctx, old)
			if err != nil {
				return err
			}
			if status != domain.AgentRefused {
				rec, repeated = old, true
				return nil
			}
		}
		rec.WriteKey = "agent/" + rec.Key + "/" + w.service().NewID()
		rec.Status, rec.CreatedAt = domain.AgentQueued, w.service().Now().UTC()
		rec.UpdatedAt = rec.CreatedAt
		return send(ctx, &rec)
	})
	return rec, repeated, err
}

// outcome is what became of a request. A YouTrack comment's is its write's.
func (w *TaskWrites) outcome(ctx context.Context, rec domain.AgentWrite) (domain.AgentWriteStatus, string, error) {
	if rec.Kind == domain.AgentComment && rec.Status == domain.AgentQueued {
		iw, err := w.Store.IssueWrite(ctx, rec.WriteKey)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return "", "", err
		case iw.Status == domain.WritePublished:
			return domain.AgentApplied, "", nil
		case iw.Status == domain.WriteFailed:
			return domain.AgentRefused, iw.Error, nil
		default:
			return domain.AgentQueued, iw.Error, nil
		}
	}
	return rec.Status, rec.Reason, nil
}

// await repeats look until it says the write is over or the call's time is up.
func (w *TaskWrites) await(ctx context.Context, look func(ctx context.Context) (bool, error)) error {
	d := w.Wait
	if d <= 0 {
		d = defaultTaskWait
	}
	wait, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	over, err := look(ctx)
	for !over && err == nil && wait.Err() == nil {
		if w.Pause != nil {
			err = w.Pause(wait)
		} else {
			select {
			case <-wait.Done():
			case <-time.After(taskPollEvery):
			}
		}
		if err == nil {
			over, err = look(ctx)
		}
	}
	return err
}

func (w *TaskWrites) result(ctx context.Context, rec domain.AgentWrite, repeated bool) (TaskWriteResult, error) {
	out := TaskWriteResult{Repeated: repeated}
	err := w.await(ctx, func(ctx context.Context) (bool, error) {
		cur, err := w.Store.AgentWrite(ctx, rec.Key)
		if err != nil {
			return false, err
		}
		out.Status, out.Reason, err = w.outcome(ctx, cur)
		out.Key = cur.IssueID
		return out.Status != domain.AgentQueued, err
	})
	return out, err
}

func (w *TaskWrites) audit(ctx context.Context, actor auth.Principal, kind, projectID string, details map[string]string) error {
	return w.service().record(ctx, auditapp.UserActor(actor), kind, projectID, "project:"+projectID, details)
}

// Create adds a task to the project's tracker. requestKey (optional) tells apart two tasks with the same texts.
func (w *TaskWrites) Create(ctx context.Context, actor auth.Principal, projectID, title, description, requestKey string) (TaskWriteResult, error) {
	var none TaskWriteResult
	title, err := writeText("title", domain.OneLine(title), true)
	if err != nil {
		return none, err
	}
	if utf8.RuneCountInString(title) > maxAgentTitle {
		return none, &domain.ValidationError{Field: "title", Code: "too_long"}
	}
	if description, err = writeText("description", description, false); err != nil {
		return none, err
	}
	yt, err := w.admit(ctx, actor, projectID)
	if err != nil {
		return none, err
	}
	var o opened
	if yt {
		if o, err = w.openForWrite(ctx, actor, projectID); err != nil {
			return none, err
		}
	}
	if err := w.checkQuotes(ctx, actor, projectID, "", title, description); err != nil {
		return none, err
	}
	hash := requestHash(actor.UserID, projectID, "create", requestKey, title, description)
	rec, repeated, err := w.once(ctx, domain.AgentWrite{Key: hash, Kind: domain.AgentCreate, ProjectID: projectID,
		ActorID: actor.UserID, ActorLogin: actor.Login}, func(ctx context.Context, rec *domain.AgentWrite) error {
		if yt {
			if err := w.Issues.RequestIssue(ctx, IssueRequest{Key: rec.WriteKey, Project: o.status.ShortName, Summary: title,
				Description: description + attribution(actor.Login), Marker: domain.WriteMarker(rec.WriteKey)}); err != nil {
				return err
			}
		} else {
			// The tracker's own request key: a second card never comes of one request.
			key, err := w.Local.Create(ctx, actor, projectID, title, description, requestHash(rec.WriteKey))
			if err != nil {
				return err
			}
			rec.IssueID, rec.Status = key, domain.AgentApplied
		}
		if err := w.Store.SaveAgentWrite(ctx, *rec); err != nil {
			return err
		}
		return w.audit(ctx, actor, KindAgentTaskCreate, projectID, map[string]string{"request": rec.Key, "issue": rec.IssueID})
	})
	if err != nil {
		return none, err
	}
	return w.result(ctx, rec, repeated)
}

// Comment adds a comment to a task of the project.
func (w *TaskWrites) Comment(ctx context.Context, actor auth.Principal, projectID, key, text, requestKey string) (TaskWriteResult, error) {
	var none TaskWriteResult
	text, err := writeText("text", text, true)
	if err != nil {
		return none, err
	}
	yt, err := w.admit(ctx, actor, projectID)
	if err != nil {
		return none, err
	}
	issue := strings.ToUpper(strings.TrimSpace(key))
	if yt {
		o, err := w.openForWrite(ctx, actor, projectID)
		if err != nil {
			return none, err
		}
		i, err := w.issueOf(ctx, actor, o, key)
		if err != nil {
			return none, err
		}
		issue = i.ID
	}
	// A restricted comment is not repeated even on its own issue: a new comment is seen by all who see the issue.
	if err := w.checkQuotes(ctx, actor, projectID, issue, text); err != nil {
		return none, err
	}
	hash := requestHash(actor.UserID, projectID, "comment", requestKey, issue, text)
	rec, repeated, err := w.once(ctx, domain.AgentWrite{Key: hash, Kind: domain.AgentComment, ProjectID: projectID,
		ActorID: actor.UserID, ActorLogin: actor.Login, IssueID: issue}, func(ctx context.Context, rec *domain.AgentWrite) error {
		if yt {
			if err := w.Sync.AgentComment(ctx, rec.WriteKey, projectID, issue, text+attribution(actor.Login), actor.Owner); err != nil {
				return err
			}
		} else {
			k, err := w.Local.Comment(ctx, actor, projectID, key, text)
			if err != nil {
				return err
			}
			rec.IssueID, rec.Status = k, domain.AgentApplied
		}
		if err := w.Store.SaveAgentWrite(ctx, *rec); err != nil {
			return err
		}
		return w.audit(ctx, actor, KindAgentTaskComment, projectID, map[string]string{"request": rec.Key, "issue": rec.IssueID})
	})
	if err != nil {
		return none, err
	}
	return w.result(ctx, rec, repeated)
}

// SetStage moves a task of the project to a stage of its board. A stage that closes the task is not the agent's to give.
// Asking again is harmless: a task that is there stays.
func (w *TaskWrites) SetStage(ctx context.Context, actor auth.Principal, projectID, key, stage string) (TaskWriteResult, error) {
	var none TaskWriteResult
	stage = strings.TrimSpace(stage)
	if stage == "" || len(stage) > maxAgentName {
		return none, &domain.ValidationError{Field: "stage", Code: "required"}
	}
	yt, err := w.admit(ctx, actor, projectID)
	if err != nil {
		return none, err
	}
	if !yt {
		var moved bool
		var name string
		if err := w.service().inTx(ctx, func(ctx context.Context) error {
			if name, moved, err = w.Local.SetStage(ctx, actor, projectID, key, stage); err != nil || !moved {
				return err
			}
			return w.audit(ctx, actor, KindAgentTaskStage, projectID,
				map[string]string{"issue": strings.ToUpper(strings.TrimSpace(key)), "to": name})
		}); err != nil {
			return none, err
		}
		return TaskWriteResult{Status: domain.AgentApplied, Key: strings.ToUpper(strings.TrimSpace(key)), Stage: name, Repeated: !moved}, nil
	}
	o, err := w.openForWrite(ctx, actor, projectID)
	if err != nil {
		return none, err
	}
	i, err := w.issueOf(ctx, actor, o, key)
	if err != nil {
		return none, err
	}
	state, err := w.stateOf(ctx, o, stage)
	if err != nil {
		return none, err
	}
	repeated := strings.EqualFold(i.State, state)
	if !repeated {
		if err := w.service().inTx(ctx, func(ctx context.Context) error {
			if err := w.Moves.Move(ctx, actor, projectID, i.ID, state); err != nil {
				return err
			}
			return w.audit(ctx, actor, KindAgentTaskStage, projectID, map[string]string{"issue": i.ID, "from": i.State, "to": state})
		}); err != nil {
			return none, err
		}
	}
	out := TaskWriteResult{Key: i.ID, Repeated: repeated}
	err = w.await(ctx, func(ctx context.Context) (bool, error) {
		moves, err := w.Boards.Store.BoardMoves(ctx, projectID)
		if err != nil {
			return false, err
		}
		out.Status, out.Reason, out.Detail, out.Notice = domain.AgentApplied, "", "", ""
		if m, ok := moves[i.ID]; ok && m.To == state {
			out.Status = domain.AgentQueued
			if m.Refused != "" {
				out.Status, out.Reason = domain.AgentRefused, m.Refused
				if out.Detail = agentName(m.Detail); out.Detail != "" {
					out.Notice = UntrustedNotice
				}
			}
		}
		now, err := w.Boards.Store.StoredBoardIssue(ctx, projectID, i.ID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return false, err
		}
		out.Stage = agentName(now.State)
		return out.Status != domain.AgentQueued, nil
	})
	return out, err
}

// stateOf is the board's own spelling of the stage, which may be neither unknown nor one that closes the task.
func (w *TaskWrites) stateOf(ctx context.Context, o opened, stage string) (string, error) {
	known := map[string]bool{} // state -> closes the task
	for _, c := range o.sync.Schema.Columns {
		for _, s := range c.States {
			known[s] = c.Resolved
		}
	}
	counts, err := w.Boards.Store.CountBoardIssues(ctx, o.projectID, BoardSelect{Restricted: true})
	if err != nil {
		return "", err
	}
	for _, c := range counts {
		// The copy knows which states resolve; without columns it also names the states there are.
		if _, ok := known[c.State]; c.State != "" && (ok || len(o.sync.Schema.Columns) == 0) {
			known[c.State] = known[c.State] || c.Resolved
		}
	}
	names := make([]string, 0, len(known))
	for s := range known {
		names = append(names, s)
	}
	slices.Sort(names)
	at := slices.IndexFunc(names, func(s string) bool { return strings.EqualFold(s, stage) })
	switch {
	case at < 0 || !domain.Settable(o.sync.Schema.Field, names[at]):
		return "", &domain.ValidationError{Field: "stage", Code: "state_unknown"}
	case known[names[at]]:
		return "", &domain.ValidationError{Field: "stage", Code: "closes_task"}
	}
	return names[at], nil
}

// OnCreated is IssueWriter's: the issue is there.
func (w *TaskWrites) OnCreated(ctx context.Context, writeKey, issueID, _ string) error {
	return w.service().inTx(ctx, func(ctx context.Context) error {
		rec, err := w.settle(ctx, writeKey, domain.AgentApplied, "", issueID)
		if err != nil || rec.ProjectID == "" {
			return err
		}
		return w.Boards.Store.HurryBoard(ctx, rec.ProjectID)
	})
}

// OnFailed is IssueWriter's: it never will be.
func (w *TaskWrites) OnFailed(ctx context.Context, writeKey, code string) error {
	return w.service().inTx(ctx, func(ctx context.Context) error { return w.refused(ctx, writeKey, code) })
}

// OnRefusedComment is IssueSync's: the comment never will be posted. It runs in the write-back's transaction.
func (w *TaskWrites) OnRefusedComment(ctx context.Context, writeKey, code string) error {
	return w.refused(ctx, writeKey, code)
}

// settle changes a request that is still queued and returns it; an empty one when there is nothing to change.
func (w *TaskWrites) settle(ctx context.Context, writeKey string, status domain.AgentWriteStatus, reason, issueID string) (domain.AgentWrite, error) {
	rec, err := w.Store.AgentWriteByWriteKey(ctx, writeKey)
	if errors.Is(err, domain.ErrNotFound) || err == nil && rec.Status != domain.AgentQueued {
		return domain.AgentWrite{}, nil
	}
	if err != nil {
		return domain.AgentWrite{}, err
	}
	rec.Status, rec.Reason, rec.UpdatedAt = status, reason, w.service().Now().UTC()
	if issueID != "" {
		rec.IssueID = issueID
	}
	return rec, w.Store.SaveAgentWrite(ctx, rec)
}

func (w *TaskWrites) refused(ctx context.Context, writeKey, code string) error {
	rec, err := w.settle(ctx, writeKey, domain.AgentRefused, code, "")
	if err != nil || rec.ProjectID == "" {
		return err
	}
	return w.audit(ctx, auth.Principal{UserID: rec.ActorID, Login: rec.ActorLogin}, KindAgentRefused, rec.ProjectID,
		map[string]string{"request": rec.Key, "issue": rec.IssueID, "reason": code})
}

type agentCreatePayload struct {
	Key     string `json:"key"`
	Project string `json:"project"`
}

// HandleCreate is the outbox handler of TopicAgentCreateIssue: the project must still be linked where the request named.
func (w *TaskWrites) HandleCreate(ctx context.Context, d messaging.Delivery) error {
	var p agentCreatePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.Key == "" {
		return messaging.Permanent(errors.New("malformed create issue payload"))
	}
	rec, err := w.Store.AgentWriteByWriteKey(ctx, p.Key)
	if errors.Is(err, domain.ErrNotFound) {
		return messaging.Permanent(errors.New("unknown agent write")) // the project is gone
	}
	if err != nil {
		return err
	}
	short, err := w.Issues.Binding(ctx, rec.ProjectID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrNotBound) {
		return err
	}
	if !strings.EqualFold(short, p.Project) {
		if err := w.OnFailed(ctx, p.Key, "other_project"); err != nil {
			return err
		}
		return messaging.Permanent(errors.New("the project is linked elsewhere now"))
	}
	return w.Issues.HandleCreateIssue(ctx, d)
}

// HandleDead is the outbox dead-letter hook of TopicAgentCreateIssue.
func (w *TaskWrites) HandleDead(ctx context.Context, d messaging.Delivery, _ error) error {
	var p agentCreatePayload
	if json.Unmarshal(d.Payload, &p) != nil || p.Key == "" {
		return nil
	}
	return w.refused(ctx, p.Key, DeadCode)
}

// HandleRetried is its retry hook: a message put back is queued again.
func (w *TaskWrites) HandleRetried(ctx context.Context, d messaging.Delivery) error {
	rec, err := w.Store.AgentWriteByWriteKey(ctx, strings.TrimPrefix(d.Key, "create_issue/"))
	if errors.Is(err, domain.ErrNotFound) || err == nil && rec.Status != domain.AgentRefused {
		return nil
	}
	if err != nil {
		return err
	}
	rec.Status, rec.Reason, rec.UpdatedAt = domain.AgentQueued, "", w.service().Now().UTC()
	return w.Store.SaveAgentWrite(ctx, rec)
}
