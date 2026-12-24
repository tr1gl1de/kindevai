package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// TopicYouTrackWrite delivers one write-back of a task to YouTrack (KIN-38): a comment, a state change or a
// Knowledge Base section. The message key is the write's correlation id.
const TopicYouTrackWrite = "youtrack.write"

// Alert Center hooks of the write-back (KIN-107): a write marked failed raises a project alert; the next write of
// the task that is published closes it.
const (
	TopicYouTrackWriteFailed    = "alerts.youtrack_write_failed"
	TopicYouTrackWritePublished = "alerts.youtrack_write_published"
)

// IssueOrderingKey is the outbox ordering key of an issue's writes (comments, state changes): they reach YouTrack in
// the order they were enqueued (the final comment never before the state change of the same transition). KIN-117:
// ordered per target, not per task, so an article write in retry never holds back the issue's writes.
func IssueOrderingKey(issueID string) string { return "youtrack/issue/" + issueID }

// ArticleOrderingKey orders the writes of one Knowledge Base article (of any task).
func ArticleOrderingKey(articleID string) string { return "youtrack/article/" + articleID }

// SupersededCode is the code of a state or article write skipped at delivery because a newer write of the same
// issue state or article section was enqueued after it (KIN-117): sending it would undo the newer one.
const SupersededCode = "superseded"

// AlertOrderingKey orders a task's write-back alerts, so a close never overtakes the failure it closes.
func AlertOrderingKey(taskID string) string { return "youtrack-write/task/" + taskID }

// MaxArticleAttempts bounds the read → recompute → revision check rounds of one article write.
const MaxArticleAttempts = 3

// ArticleRevision is an article's content and its `updated` time (Unix ms), the revision a write checks.
type ArticleRevision struct {
	Content string
	Updated int64
}

// SyncClient writes to YouTrack as the integration user (the connection's token). It runs only from outbox
// deliveries.
type SyncClient interface {
	// IssueComments returns the texts of the issue's comments (the newest ones; the marker search needs only those
	// the platform may have posted recently).
	IssueComments(ctx context.Context, baseURL string, token domain.Secret, issueID string) ([]string, error)
	AddComment(ctx context.Context, baseURL string, token domain.Secret, issueID, text string) error
	// SetState gives the issue the value of its field; field "" is the issue's state field. ErrStateUnsent: it could not be
	// put to YouTrack at all.
	SetState(ctx context.Context, baseURL string, token domain.Secret, issueID, field, state string) error
	ArticleRevision(ctx context.Context, baseURL string, token domain.Secret, articleID string) (ArticleRevision, error)
	UpdateArticle(ctx context.Context, baseURL string, token domain.Secret, articleID, content string) error
}

// ErrStateUnsent: the change could not be put to YouTrack (no such field or value, or a command it cannot read). It is
// not a refusal of a rule, and a retry does not help.
var ErrStateUnsent = errors.New("youtrack: the state change cannot be sent")

// UnsentCode is the error code of a write that failed with ErrStateUnsent.
const UnsentCode = "unsent"

// WriteStore keeps the writes and the projects' state maps.
type WriteStore interface {
	StateMap(ctx context.Context, projectID string) (domain.StateMap, error)   // domain.ErrNotFound when unbound
	BoardSync(ctx context.Context, projectID string) (domain.BoardSync, error) // domain.ErrNotFound when never read
	SaveIssueWrite(ctx context.Context, w domain.IssueWrite) error
	MarkIssueWrite(ctx context.Context, key string, s domain.WriteStatus, code string, attempts int, at time.Time) error
	// MoveIssueWrite changes a write's status only while it is from (code "" keeps its error) and reports whether it
	// did; domain.ErrNotFound for an unknown key (KIN-108).
	MoveIssueWrite(ctx context.Context, key string, from, to domain.WriteStatus, code string, attempts int, at time.Time) (bool, error)
	TaskPublication(ctx context.Context, taskID string) (domain.Publication, error)
	// NewerWrites looks at the writes enqueued after key (KIN-117): superseded when one is of the same kind for the
	// same issue (state) or the same article section (article); overtaken when a comment or state write of the same
	// issue was already published (not merely superseded).
	NewerWrites(ctx context.Context, key string) (superseded, overtaken bool, err error)
	// FollowsFailure reports whether the write key is the first of its task published after the task's latest
	// failed write (in enqueue order): the publication that closes the task's write-back alert (KIN-107).
	FollowsFailure(ctx context.Context, key string) (bool, error)
}

// IssueSync is the write-back: the request methods run in the caller's transaction (the workflow's task change)
// and enqueue; HandleWrite delivers. Writes run as the integration user.
type IssueSync struct {
	Connection YouTrackConnection
	Client     SyncClient
	Outbox     Outbox
	Store      WriteStore
	// Moves (optional) hears what became of the cards people moved (KIN-381).
	Moves MoveOutcomes
	// Issues (optional) checks, before an agent's comment is posted, that the issue is still the project's (KIN-649).
	Issues TrackerIssues
	// OnAgentRefused (optional) hears of an agent's comment that will never be posted.
	OnAgentRefused func(ctx context.Context, key, code string) error
	// Tx (optional) records a delivery's outcome and its alert atomically.
	Tx  TxRunner
	Now func() time.Time
	// MaxAttempts must equal the outbox's MaxAttempts (default: the messaging default): the last attempt's failure
	// fails the write.
	MaxAttempts int
}

func (s *IssueSync) maxAttempts() int {
	if s.MaxAttempts > 0 {
		return s.MaxAttempts
	}
	return messaging.Config{}.WithDefaults().MaxAttempts
}

// MoveOutcomes hears what became of a card's move. Both run after the delivery's own outcome is stored. MoveRefused with
// DeadCode runs in the transaction that buries the message, so it may not call YouTrack.
type MoveOutcomes interface {
	// MoveTaken: YouTrack set the state (and may have changed more: a workflow has the last word).
	MoveTaken(ctx context.Context, projectID, issueID, key string) error
	// MoveRefused: it did not, for good. cause may be nil.
	MoveRefused(ctx context.Context, projectID, issueID, key, code string, cause error) error
}

type writePayload struct {
	Move      bool             `json:"move,omitempty"` // KIN-381: a person moved the card; no task, no alert
	Kind      domain.WriteKind `json:"kind"`
	TaskID    string           `json:"taskId"`
	ProjectID string           `json:"projectId,omitempty"` // KIN-107: the project of the failure alert
	Issue     string           `json:"issue"`
	Text      string           `json:"text,omitempty"`
	Field     string           `json:"field,omitempty"` // KIN-641: the state's field; "" the issue's state field
	State     string           `json:"state,omitempty"`
	// Command is what messages queued before KIN-641 carry instead of Field and State: "<field> {<state>}".
	Command string `json:"command,omitempty"`
	Article string `json:"article,omitempty"`
	Section string `json:"section,omitempty"`
	Content string `json:"content,omitempty"`
	// Agent: a comment a person had an agent write (KIN-649): no task, no alert; Owner: that person sees restricted issues.
	Agent bool  `json:"agent,omitempty"`
	Owner bool  `json:"owner,omitempty"`
	At    int64 `json:"at,omitempty"` // KIN-117: when it was enqueued (Unix s), for a delayed comment's note
}

var bracedCommandRE = regexp.MustCompile(`^(.+?) \{([^{}]+)\}$`)

// stateChange is the field and value to set, also for a message queued before KIN-641 (a dead one put back into the
// queue). Its "State" was a constant of the write-back, not the project's field.
func (p writePayload) stateChange() (field, state string) {
	if m := bracedCommandRE.FindStringSubmatch(p.Command); p.State == "" && m != nil {
		if m[1] == "State" {
			return "", m[2]
		}
		return m[1], m[2]
	}
	return p.Field, p.State
}

// Bounds of a write (the outbox payload holds at most messaging.MaxPayloadBytes).
const (
	MaxCommentBytes = 16 << 10
	MaxSectionBytes = 1 << 10
	MaxContentBytes = 24 << 10
	maxWriteKey     = 200
	maxAlertKey     = 256
)

var articleRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,19}-A-[1-9][0-9]{0,9}$`)

func (s *IssueSync) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

// Comment enqueues a comment on the task's issue; a text over MaxCommentBytes is cut (a comment never fails the
// task change that writes it).
func (s *IssueSync) Comment(ctx context.Context, key, taskID, projectID, issueID, text string) error {
	code := ""
	if strings.TrimSpace(text) == "" {
		code = "invalid_text"
	}
	text = clip(text, MaxCommentBytes)
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteComment, TaskID: taskID, ProjectID: projectID, Issue: issueID,
		Text: text}, code)
}

// State enqueues the YouTrack state the project maps taskState to; an unmapped state or an unbound project writes
// nothing (the default: comments only).
func (s *IssueSync) State(ctx context.Context, key, taskID, projectID, issueID, taskState string) error {
	m, err := s.Store.StateMap(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	state := m[taskState]
	if state == "" {
		return nil
	}
	field := ""
	switch b, err := s.Store.BoardSync(ctx, projectID); {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return err
	case strings.HasPrefix(issueID, b.ShortName+"-"):
		field = b.Schema.Field // the project's board says which field holds the state
	}
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteState, TaskID: taskID, ProjectID: projectID, Issue: issueID,
		Field: field, State: state}, "")
}

// Move enqueues the state a person gave an issue on the board (KIN-381), in order with the writes of the issue's task.
func (s *IssueSync) Move(ctx context.Context, key, projectID, issueID, field, state string) error {
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteState, Move: true, ProjectID: projectID, Issue: issueID,
		Field: field, State: state}, "")
}

// AgentComment enqueues the comment a person had an agent write (KIN-649). The caller checked the person's rights.
func (s *IssueSync) AgentComment(ctx context.Context, key, projectID, issueID, text string, owner bool) error {
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteComment, Agent: true, Owner: owner, ProjectID: projectID,
		Issue: issueID, Text: text}, "")
}

// SetState enqueues a state change of the task that the caller has already checked (KIN-477: a tracker action of the
// task's agent). An empty state is refused.
func (s *IssueSync) SetState(ctx context.Context, key, taskID, projectID, issueID, field, state string) error {
	if state == "" {
		return &domain.ValidationError{Field: "state", Code: "required"}
	}
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteState, TaskID: taskID, ProjectID: projectID, Issue: issueID,
		Field: field, State: state}, "")
}

// Article enqueues a Knowledge Base section (replaced or added) for the task.
func (s *IssueSync) Article(ctx context.Context, key, taskID, projectID, issueID, articleID, section, content string) error {
	code := ""
	switch {
	case !articleRE.MatchString(articleID):
		code, articleID = "invalid_article", ""
	case strings.TrimSpace(section) == "" || len(section) > MaxSectionBytes || strings.ContainsAny(section, "\r\n"):
		code = "invalid_section"
	case redact.Outbound(strings.TrimSpace(section)) != strings.TrimSpace(section):
		// The article's heading is matched by its exact text: a masked one would be added next to it (KIN-635).
		code = "invalid_section"
	case strings.TrimSpace(content) == "" || len(content) > MaxContentBytes:
		code = "invalid_content"
	}
	return s.enqueue(ctx, key, writePayload{Kind: domain.WriteArticle, TaskID: taskID, ProjectID: projectID, Issue: issueID,
		Article: articleID,
		Section: strings.TrimSpace(section), Content: content}, code)
}

// OwnArticles keeps the articles of the YouTrack project the kindevai project is bound to: the others are never
// written (KIN-635).
func (s *IssueSync) OwnArticles(ctx context.Context, projectID string, ids []string) ([]string, error) {
	shortName, err := s.boundTo(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var own []string
	for _, id := range ids {
		if domain.ArticleOfProject(id, shortName) {
			own = append(own, id)
		}
	}
	return own, nil
}

// boundTo is the short name of the project's YouTrack project ("" when it has none).
func (s *IssueSync) boundTo(ctx context.Context, projectID string) (string, error) {
	shortName, err := s.Connection.YouTrackProjectOf(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrNotBound) {
		return "", nil
	}
	return shortName, err
}

// Publication sums the task's writes for the task page.
func (s *IssueSync) Publication(ctx context.Context, taskID string) (domain.Publication, error) {
	return s.Store.TaskPublication(ctx, taskID)
}

// enqueue records the write and its outbox message. A write that cannot be sent (reject, a malformed issue id, a
// payload over the outbox limit) is recorded as failed instead: the write-back never fails the task change that
// asked for it. Only storage errors are returned.
func (s *IssueSync) enqueue(ctx context.Context, key string, p writePayload, reject string) error {
	if key == "" || len(key) > maxWriteKey || p.TaskID == "" && !p.Move && !p.Agent {
		return &domain.ValidationError{Field: "key", Code: "invalid"}
	}
	if id, err := domain.NewIssueID(p.Issue); reject == "" && (err != nil || id != p.Issue) {
		reject = "invalid_issue"
	}
	// The agent's words may look like a credential; the outbox refuses that, which would fail the caller (KIN-635).
	p.Text, p.Section, p.Content = redact.Outbound(p.Text), redact.Outbound(p.Section), redact.Outbound(p.Content)
	p.At = s.now().Unix()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // Markdown keeps its < > & unexpanded within the payload limit
	if err := enc.Encode(p); err != nil {
		return err
	}
	b := bytes.TrimSpace(buf.Bytes())
	if reject == "" && len(b) > messaging.MaxPayloadBytes {
		reject = "too_large"
	}
	if reject != "" && (p.Move || p.Agent) {
		return &domain.ValidationError{Field: "state", Code: reject} // the person is there to be told
	}
	now := s.now()
	target, order := "", IssueOrderingKey(p.Issue)
	if p.Kind == domain.WriteArticle {
		target, order = p.Article+"#"+p.Section, ArticleOrderingKey(p.Article)
	}
	if err := s.Store.SaveIssueWrite(ctx, domain.IssueWrite{Key: key, TaskID: p.TaskID, IssueID: clip(p.Issue, 64),
		Kind: p.Kind, Target: target, CreatedAt: now}); err != nil {
		return err
	}
	if reject != "" {
		if err := s.Store.MarkIssueWrite(ctx, key, domain.WriteFailed, reject, 0, now); err != nil {
			return err
		}
		return s.alertFailed(ctx, key, p, reject)
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicYouTrackWrite, Key: key,
		Payload: b, OrderingKey: order}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", TopicYouTrackWrite, err)
	}
	return nil
}

// DeadCode is the error code of a write whose outbox message went dead outside HandleWrite (KIN-108).
const DeadCode = "dead"

// HandleDead is the outbox dead-letter hook of TopicYouTrackWrite (KIN-108): it runs in the transaction that marks
// the message dead, whatever killed it (a handler panic, no handler, a crash on the last attempt). A write still
// pending fails with DeadCode and raises the write-back alert; a write the handler already failed or published keeps
// its outcome, so the hook is idempotent and never alerts twice.
func (s *IssueSync) HandleDead(ctx context.Context, d messaging.Delivery, _ error) error {
	var p writePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		p = writePayload{} // undecodable: fail the write without an alert (its project is unknown)
	}
	moved, err := s.Store.MoveIssueWrite(ctx, d.Key, domain.WritePending, domain.WriteFailed, DeadCode, d.Attempt, s.now())
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if p.Move { // also when it was sent and only its end could not be stored: no card waits for ever
		return s.moveRefused(ctx, p, d.Key, DeadCode, nil)
	}
	if err != nil || !moved {
		return nil
	}
	return s.alertFailed(ctx, d.Key, p, DeadCode)
}

// HandleRetried is the outbox retry hook of TopicYouTrackWrite (KIN-108): a dead message put back into the queue (the
// outbox retry API, RetryUnhandled) makes its failed write pending again ("awaiting publication") with its last
// error. The write-back alert stays open until a write of the task is published.
func (s *IssueSync) HandleRetried(ctx context.Context, d messaging.Delivery) error {
	_, err := s.Store.MoveIssueWrite(ctx, d.Key, domain.WriteFailed, domain.WritePending, "", 0, s.now())
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	return err
}

// errConflict: the article kept changing between our read and our revision check.
var errConflict = errors.New("youtrack article changed while writing")

// HandleWrite is the outbox handler of TopicYouTrackWrite. Each kind is idempotent: a comment is looked up by its
// marker first, a state command sets the same state again, and an article section already in place is not
// rewritten. A retryable failure leaves the write pending with its error ("awaiting publication").
func (s *IssueSync) HandleWrite(ctx context.Context, d messaging.Delivery) error {
	var p writePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return s.fail(ctx, d, writePayload{}, "malformed", errors.New("malformed youtrack write payload"))
	}
	superseded, overtaken, err := s.Store.NewerWrites(ctx, d.Key)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if superseded && (p.Kind == domain.WriteState || p.Kind == domain.WriteArticle) {
		// KIN-117: e.g. a dead write retried by hand after a newer one went out; it would set the older state or
		// section again. Nothing is sent; the write is done, shown as superseded, and closes no alert.
		err := s.Store.MarkIssueWrite(ctx, d.Key, domain.WritePublished, SupersededCode, d.Attempt, s.now())
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		return s.moveTaken(ctx, p, d.Key) // a newer change of the state decides: the card shows what YouTrack has
	}
	if p.Move {
		// Sent already, only its end could not be stored: sending it again might undo what came after it.
		sent, err := s.Store.MoveIssueWrite(ctx, d.Key, domain.WritePublished, domain.WritePublished, "", d.Attempt, s.now())
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if sent {
			return s.moveTaken(ctx, p, d.Key)
		}
	}
	if overtaken && p.Kind == domain.WriteComment {
		p.Text = delayedNote(p.At) + p.Text // YouTrack cannot reorder comments: say this one is late
	}
	set, err := s.Connection.YouTrackSettings(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured), errors.Is(err, domain.ErrSecretNotSet):
		return s.fail(ctx, d, p, "not_configured", fmt.Errorf("youtrack: %w", err))
	case err != nil:
		return err
	}
	if p.Agent {
		code, err := s.agentTarget(ctx, set, p)
		if code != "" {
			return s.fail(ctx, d, p, code, errors.New("the issue may not be written to: "+code))
		}
		if err != nil {
			return s.classify(ctx, d, p, err)
		}
	}
	switch p.Kind {
	case domain.WriteComment:
		err = s.comment(ctx, set, d.Key, p)
	case domain.WriteState:
		field, state := p.stateChange()
		err = s.Client.SetState(ctx, set.BaseURL, set.Token, p.Issue, field, state)
	case domain.WriteArticle:
		// Checked as it is delivered: the token reaches every article, and the binding may have changed (KIN-635).
		var shortName string
		if shortName, err = s.boundTo(ctx, p.ProjectID); err != nil {
			return err
		}
		if !domain.ArticleOfProject(p.Article, shortName) {
			return s.fail(ctx, d, p, "other_project", errors.New("the article is not of the project's YouTrack project"))
		}
		err = s.article(ctx, set, p)
	default:
		return s.fail(ctx, d, p, "malformed", fmt.Errorf("youtrack write kind %q", p.Kind))
	}
	if err != nil {
		return s.classify(ctx, d, p, err)
	}
	if p.Move {
		if err := s.Store.MarkIssueWrite(ctx, d.Key, domain.WritePublished, "", d.Attempt, s.now()); err != nil {
			return err
		}
		return s.moveTaken(ctx, p, d.Key)
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		if err := s.Store.MarkIssueWrite(ctx, d.Key, domain.WritePublished, "", d.Attempt, s.now()); err != nil {
			return err
		}
		return s.alertPublished(ctx, d.Key, p)
	})
}

// agentTarget looks at the issue as YouTrack has it now: the project may have been linked elsewhere, the issue moved,
// or closed to some people since the comment was asked for.
func (s *IssueSync) agentTarget(ctx context.Context, set YouTrackSettings, p writePayload) (string, error) {
	shortName, err := s.boundTo(ctx, p.ProjectID)
	if err != nil {
		return "", err
	}
	if prefix, _, _ := strings.Cut(p.Issue, "-"); shortName == "" || !strings.EqualFold(prefix, shortName) {
		return "other_project", nil
	}
	if s.Issues == nil {
		return "", nil
	}
	i, err := s.Issues.BoardIssue(ctx, set.BaseURL, set.Token, p.Issue, "")
	if err != nil {
		return "", err
	}
	own, ok := i.Of(shortName)
	switch {
	case !ok || own.ID != p.Issue:
		return "other_project", nil
	case own.Restricted && !p.Owner:
		return "not_found", nil
	}
	return "", nil
}

// delayedNote heads a comment posted after later updates of its issue (KIN-117).
func delayedNote(at int64) string {
	if at <= 0 {
		return "_Delayed: posted after later updates of this issue._\n\n"
	}
	return "_Delayed: written " + time.Unix(at, 0).UTC().Format("2006-01-02 15:04 UTC") +
		", posted after later updates of this issue._\n\n"
}

func (s *IssueSync) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Tx == nil {
		return fn(ctx)
	}
	return s.Tx.InTx(ctx, fn)
}

// alertFailed raises the Alert Center's project alert of a failed write (KIN-107). A write enqueued before the
// payload carried its project raises none.
func (s *IssueSync) alertFailed(ctx context.Context, key string, p writePayload, code string) error {
	if p.Agent && s.OnAgentRefused != nil {
		return s.OnAgentRefused(ctx, key, code)
	}
	if p.ProjectID == "" || p.Move || p.Agent {
		return nil
	}
	// The key is unique per failure: a write that fails again after a retry raises the alert again (KIN-108).
	failure := "youtrack/" + key + "/failed/" + strconv.FormatInt(s.now().UnixNano(), 10)
	return s.alert(ctx, TopicYouTrackWriteFailed, failure, p.TaskID, map[string]string{
		"projectId": p.ProjectID, "taskId": p.TaskID, "issue": clip(p.Issue, 64), "kind": string(p.Kind), "code": code})
}

// alertPublished closes the task's write-back alert when this is the first write published after its latest
// failure; a write enqueued before that failure does not close it.
func (s *IssueSync) alertPublished(ctx context.Context, key string, p writePayload) error {
	if p.ProjectID == "" || p.Agent {
		return nil
	}
	closes, err := s.Store.FollowsFailure(ctx, key)
	if err != nil || !closes {
		return err
	}
	return s.alert(ctx, TopicYouTrackWritePublished, "youtrack/"+key+"/published", p.TaskID,
		map[string]string{"projectId": p.ProjectID, "taskId": p.TaskID})
}

func (s *IssueSync) alert(ctx context.Context, topic, key, taskID string, body map[string]string) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if len(key) > maxAlertKey { // the write key is at most maxWriteKey; keep the alert's within the outbox limit
		key = key[:maxAlertKey]
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: topic, Key: key, Payload: b,
		OrderingKey: AlertOrderingKey(taskID)}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", topic, err)
	}
	return nil
}

func (s *IssueSync) comment(ctx context.Context, set YouTrackSettings, key string, p writePayload) error {
	marker := domain.WriteMarker(key)
	texts, err := s.Client.IssueComments(ctx, set.BaseURL, set.Token, p.Issue)
	if err != nil {
		return err
	}
	for _, t := range texts {
		if strings.Contains(t, marker) {
			return nil // posted by an attempt whose response was lost
		}
	}
	return s.Client.AddComment(ctx, set.BaseURL, set.Token, p.Issue, strings.TrimRight(p.Text, "\n")+"\n\n`"+marker+"`")
}

// article recomputes the section on the article as read, then checks right before the write that the article is
// still at that revision; a change in between re-reads and recomputes. YouTrack has no conditional update, so the
// window between the check and the write stays as small as one request.
func (s *IssueSync) article(ctx context.Context, set YouTrackSettings, p writePayload) error {
	for range MaxArticleAttempts {
		rev, err := s.Client.ArticleRevision(ctx, set.BaseURL, set.Token, p.Article)
		if err != nil {
			return err
		}
		next := domain.ReplaceSection(rev.Content, p.Section, p.Content)
		if next == rev.Content {
			return nil
		}
		check, err := s.Client.ArticleRevision(ctx, set.BaseURL, set.Token, p.Article)
		if err != nil {
			return err
		}
		if check.Updated != rev.Updated || check.Content != rev.Content {
			continue
		}
		return s.Client.UpdateArticle(ctx, set.BaseURL, set.Token, p.Article, next)
	}
	return errConflict
}

// fail marks the write failed, raises its alert and drops the message; if that cannot be recorded, the delivery is
// retried.
func (s *IssueSync) fail(ctx context.Context, d messaging.Delivery, p writePayload, code string, cause error) error {
	err := s.inTx(ctx, func(ctx context.Context) error {
		err := s.Store.MarkIssueWrite(ctx, d.Key, domain.WriteFailed, code, d.Attempt, s.now())
		if errors.Is(err, domain.ErrNotFound) {
			return nil // not tracked (a write enqueued before its record): nothing to show or alert
		}
		if err != nil {
			return err
		}
		return s.alertFailed(ctx, d.Key, p, code)
	})
	if err == nil && p.Move {
		err = s.moveRefused(ctx, p, d.Key, code, cause)
	}
	if err != nil {
		return fmt.Errorf("recording failure %s: %w", code, err)
	}
	return messaging.Permanent(cause)
}

func (s *IssueSync) moveTaken(ctx context.Context, p writePayload, key string) error {
	if s.Moves == nil || !p.Move {
		return nil
	}
	return s.Moves.MoveTaken(ctx, p.ProjectID, p.Issue, key)
}

func (s *IssueSync) moveRefused(ctx context.Context, p writePayload, key, code string, cause error) error {
	if s.Moves == nil {
		return nil
	}
	return s.Moves.MoveRefused(ctx, p.ProjectID, p.Issue, key, code, cause)
}

// classify fails permanently on what a retry cannot fix; anything else stays pending with its error and is retried.
func (s *IssueSync) classify(ctx context.Context, d messaging.Delivery, p writePayload, err error) error {
	var se *StatusError
	switch {
	case errors.Is(err, errConflict):
		return s.fail(ctx, d, p, "conflict", err)
	case errors.Is(err, ErrStateUnsent):
		return s.fail(ctx, d, p, UnsentCode, err)
	case errors.As(err, &se) && (se.Status == 401 || se.Status == 403):
		return s.fail(ctx, d, p, "unauthorized", err)
	case errors.As(err, &se) && se.Permanent():
		return s.fail(ctx, d, p, fmt.Sprintf("http_%d", se.Status), err)
	case errors.Is(err, domain.ErrIssueNotFound):
		return s.fail(ctx, d, p, "not_found", err)
	}
	code := "unavailable"
	if errors.As(err, &se) {
		code = fmt.Sprintf("http_%d", se.Status)
	}
	if d.Attempt >= s.maxAttempts() || messaging.IsPermanent(err) {
		return s.fail(ctx, d, p, code, err) // the outbox gives up now: the write is not "awaiting publication" any more
	}
	if merr := s.Store.MarkIssueWrite(ctx, d.Key, domain.WritePending, code, d.Attempt, s.now()); merr != nil &&
		!errors.Is(merr, domain.ErrNotFound) {
		return errors.Join(err, merr)
	}
	return err
}

// clip cuts s to at most n bytes on a rune boundary, marking the cut.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	const mark = "\n…"
	s = s[:n-len(mark)]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + mark
}
