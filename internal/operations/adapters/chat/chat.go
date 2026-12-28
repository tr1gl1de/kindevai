// Package chat adds a project's chat with the orchestrator to the catalogue (KIN-702): an external agent asks it for
// something and follows the answer. What it asks never changes anything by itself: every action of the answer but a
// report, which only reads (KIN-704), is a card a person confirms in the panel, and no operation confirms one. The runs of the panel's own agents are not offered
// these operations (their lists are closed), so an answer never asks the chat again.
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// The operations' names.
const (
	Ask  = "ask_project"
	Read = "get_project_chat"
)

const (
	defaultPage = 20
	maxPage     = 50
	maxCards    = 20
	// An answer over the transport's 256 KiB would be refused whole, so the lists stay within these many bytes of JSON.
	messageBytes = 160 << 10
	cardBytes    = 64 << 10
	maxCardText  = 1000 // bytes; the panel shows all of it
	maxCardTasks = 10
)

// Chat is a project's chat as operations.
type Chat struct {
	service *orchapp.Service
	runs    *orchapp.Runs
	logger  *slog.Logger
	// Every question starts a run of an AI CLI on somebody's machine, so they are fewer than the calls /mcp takes.
	tokens, users *ratelimit.Limiter
}

// New returns the operations of the projects' chats: a token may ask 10 questions at once and then one a minute, a
// person's tokens together 20 and then one every 30 s.
func New(runs *orchapp.Runs, logger *slog.Logger, now func() time.Time) *Chat {
	return &Chat{service: runs.Svc, runs: runs, logger: logger,
		tokens: ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, now),
		users:  ratelimit.New(ratelimit.Config{Burst: 20, Every: 30 * time.Second, MaxKeys: 10_000}, now)}
}

// Extensions are the chat's operations for the catalogue.
func (c *Chat) Extensions() []app.Extension {
	return []app.Extension{
		{Operation: app.Operation{Name: Ask, Action: true, Right: app.RightManageAI, GateAs: string(domain.ActionAnswer),
			Description: "Ask the project's orchestrator in its chat, in free text: a question about the project and its code, or " +
				"something to do. It answers later: poll " + Read + " with after = the cursor returned here. Nothing it proposes is " +
				"done until a person confirms the card in the panel, except a report you plainly ask for (\"Write a report on the " +
				"payment flow\"): it only reads the repository, and its files come into the chat.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"projectId":{"type":"string","description":"Project id, from list_projects."},` +
				`"text":{"type":"string","description":"What you ask, plain text or Markdown, at most about 7900 bytes."},` +
				`"requestKey":{"type":"string","description":"Idempotency key (a UUID): a retry with the same key within a day posts nothing new and answers the first message."}},` +
				`"required":["projectId","text"],"additionalProperties":false}`)},
			Do: c.ask},
		{Operation: app.Operation{Name: Read, Right: app.RightManageAI,
			Description: "Read the project's chat with the orchestrator: messages oldest first, the state of its current run and " +
				"the newest action cards (long texts cut). Other people's questions are answered in the same chat: the answer to your " +
				"message has toYou true and repliesTo at or after its cursor. With the code run_failed it is a failed try: " +
				"retrying true means keep polling, false that no answer comes. A report takes many minutes: its message report_done or report_failed names the files. Poll every few seconds at most.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"projectId":{"type":"string","description":"Project id, from list_projects."},` +
				`"after":{"type":"integer","description":"Only messages after this cursor (from ` + Ask + ` or next); default: the newest ones."},` +
				`"limit":{"type":"integer","description":"Messages per call, 1-50 (default 20)."}},` +
				`"required":["projectId"],"additionalProperties":false}`)},
			Do: c.read},
	}
}

// Asked is the answer of ask_project.
type Asked struct {
	MessageID string `json:"messageId"`
	Cursor    int64  `json:"cursor"`
	// Repeated: the requestKey was used before; this is the message it made then.
	Repeated bool `json:"repeated,omitempty"`
}

func (c *Chat) ask(ctx context.Context, s app.Subject, raw json.RawMessage, _ *app.Call) (any, error) {
	var a struct{ ProjectID, Text, RequestKey string }
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, app.Refuse("an argument has the wrong type")
	}
	if strings.TrimSpace(a.Text) == "" {
		return nil, app.Refuse("text is empty")
	}
	if !c.tokens.Allow(s.Origin.Ref) || !c.users.Allow(s.Principal.UserID) {
		return nil, app.Refuse("too many questions to the chat: try again in a minute")
	}
	m, repeated, err := c.service.PostFromMCP(ctx, s.Principal, a.ProjectID, s.Origin.Mark()+" "+a.Text, a.RequestKey)
	if err != nil {
		return nil, refusal(err)
	}
	// The message is stored: a run that does not start now is started later, and the client must not ask twice.
	if err := c.runs.Kick(ctx, s.Principal, a.ProjectID); err != nil {
		c.logger.Warn("orchestrator run not started", "project", a.ProjectID, "err", err)
	}
	return Asked{MessageID: m.ID, Cursor: m.Seq, Repeated: repeated}, nil
}

// Message is one message of the chat.
type Message struct {
	ID     string `json:"id"`
	Cursor int64  `json:"cursor"`
	From   string `json:"from"`          // user | orchestrator | system
	Via    string `json:"via,omitempty"` // mcp: an external agent wrote it
	Text   string `json:"text"`
	Code   string `json:"code,omitempty"` // of a platform message, e.g. run_failed
	// RepliesTo (an answer, or a run that failed) is the cursor of the newest message it is about. ToYou: that one was
	// written over MCP for the same person, so it is about the caller's messages up to there.
	RepliesTo int64 `json:"repliesTo,omitempty"`
	ToYou     bool  `json:"toYou,omitempty"`
	// Retrying (run_failed): the platform tries again by itself.
	Retrying *bool `json:"retrying,omitempty"`
	// Report and Files (report_started, report_done, report_failed): how the report stands now and the project files it
	// ended in.
	Report    *Report             `json:"report,omitempty"`
	Files     []domain.ReportFile `json:"files,omitempty"`
	CreatedAt time.Time           `json:"createdAt"`
}

// Report is a report asked for in the chat.
type Report struct {
	ID    string `json:"id"`
	State string `json:"state"`           // queued | running | done | failed | stopped
	Error string `json:"error,omitempty"` // why it failed or, while it is queued, why it waits
}

// Card is an action the orchestrator asked for. Its texts are the model's.
type Card struct {
	ID        string `json:"id"`
	MessageID string `json:"messageId,omitempty"` // the message whose answer asked for it
	Type      string `json:"type"`
	Status    string `json:"status"` // pending_confirmation: a person decides in the panel
	Reason    string `json:"reason,omitempty"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
	Stage     string `json:"stage,omitempty"`
	Key       string `json:"key,omitempty"` // of the tracker task
	Tasks     []Task `json:"tasks,omitempty"`
	Result    string `json:"result,omitempty"`
}

// Task is a panel task a card is about.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// View is the answer of get_project_chat.
type View struct {
	Messages []Message `json:"messages"`
	// Next is the cursor to go on with; More: there are later messages already. HasEarlier (without after): older ones.
	Next       int64  `json:"next"`
	More       bool   `json:"more,omitempty"`
	HasEarlier bool   `json:"hasEarlier,omitempty"`
	State      string `json:"state"`                // of the chat's current or latest run, whoever asked: idle | waiting | running | answered | failed | stopped
	WaitReason string `json:"waitReason,omitempty"` // no_runner | runners_busy | no_agent
	Cards      []Card `json:"cards"`
}

func (c *Chat) read(ctx context.Context, s app.Subject, raw json.RawMessage, _ *app.Call) (any, error) {
	var a struct {
		ProjectID    string
		After, Limit int64
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, app.Refuse("an argument has the wrong type")
	}
	if a.After < 0 {
		return nil, app.Refuse("after must not be negative")
	}
	limit := defaultPage
	if a.Limit > 0 {
		limit = int(min(a.Limit, maxPage))
	}
	// The state is read before the messages: a run that ends in between shows as running once more, never as answered
	// without its answer.
	state, wait, err := c.runs.Status(ctx, s.Principal, a.ProjectID)
	if err != nil {
		return nil, refusal(err)
	}
	list, more, err := c.service.MessagesAfter(ctx, s.Principal, a.ProjectID, a.After, limit)
	if err != nil {
		return nil, refusal(err)
	}
	acts, _, err := c.service.Actions(ctx, s.Principal, a.ProjectID, 0, maxCards)
	if err != nil {
		return nil, refusal(err)
	}
	out := View{Messages: make([]Message, 0, len(list)), Next: a.After, State: string(state),
		WaitReason: string(wait), Cards: make([]Card, 0, len(acts))}
	if out.State == "" {
		out.State = "idle"
	}
	mine := domain.Message{AuthorID: s.Principal.UserID, Origin: domain.OriginMCP}.Asker()
	askers := map[int64]string{}
	for _, m := range list {
		v := message(m)
		if v.RepliesTo > 0 {
			if _, known := askers[v.RepliesTo]; !known {
				if askers[v.RepliesTo], err = c.asker(ctx, s, a.ProjectID, v.RepliesTo); err != nil {
					return nil, refusal(err)
				}
			}
			v.ToYou = askers[v.RepliesTo] == mine
		}
		out.Messages = append(out.Messages, v)
	}
	if a.After > 0 {
		n := fitting(out.Messages, messageBytes)
		out.More = more || n < len(out.Messages)
		out.Messages = out.Messages[:n]
	} else { // the newest ones stay
		slices.Reverse(out.Messages)
		n := fitting(out.Messages, messageBytes)
		out.HasEarlier = more || n < len(out.Messages)
		out.Messages = out.Messages[:n]
		slices.Reverse(out.Messages)
	}
	if n := len(out.Messages); n > 0 {
		out.Next = out.Messages[n-1].Cursor
	}
	for _, r := range acts {
		out.Cards = append(out.Cards, card(r))
	}
	out.Cards = out.Cards[:fitting(out.Cards, cardBytes)]
	return out, nil
}

// asker is whose words the message at the cursor is; "" when it is no longer kept.
func (c *Chat) asker(ctx context.Context, s app.Subject, projectID string, cursor int64) (string, error) {
	list, _, err := c.service.Messages(ctx, s.Principal, projectID, cursor+1, 1)
	if err != nil || len(list) == 0 || list[0].Seq != cursor {
		return "", err
	}
	return list[0].Asker(), nil
}

// fitting is how many of the values, from the first on, take at most limit bytes of JSON together.
func fitting[T any](values []T, limit int) int {
	for i, v := range values {
		b, err := json.Marshal(v)
		if limit -= len(b) + 1; err != nil || limit < 0 {
			return i
		}
	}
	return len(values)
}

func message(m domain.Message) Message {
	from := "system"
	switch m.Role {
	case domain.RoleUser:
		from = "user"
	case domain.RoleAssistant:
		from = "orchestrator"
	}
	about := m.AnswersUpTo
	if about == 0 {
		about = m.Notice.Params.Asked
	}
	var report *Report
	if r := m.Report; r != nil {
		report = &Report{ID: r.ID, State: r.State, Error: r.Error}
	}
	var files []domain.ReportFile
	if r := m.Notice.Params.Report; r != nil {
		files = r.Files
	}
	return Message{Report: report, Files: files, RepliesTo: about, ID: m.ID, Cursor: m.Seq, From: from, Via: string(m.Origin), Text: m.Text, Code: string(m.Notice.Code),
		Retrying: m.Notice.Params.Retrying, CreatedAt: m.CreatedAt}
}

func card(r domain.ActionRecord) Card {
	out := Card{ID: r.ID, MessageID: r.MessageID, Type: r.Type, Status: string(r.Status), Reason: r.Reason, Result: r.Result}
	if p := r.Proposal; p != nil {
		out.Title, out.Text, out.Stage = p.Title, domain.CutReply(p.Text, maxCardText), p.Stage
	}
	if r.Issue != nil {
		out.Key = r.Issue.Key
	}
	for _, t := range r.Tasks[:min(len(r.Tasks), maxCardTasks)] {
		out.Tasks = append(out.Tasks, Task{ID: t.ID, Title: t.Title, State: t.State})
	}
	return out
}

// refusal words what the client may be told; anything else stays internal.
func refusal(err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound): // also a member who may not manage the project's AI: as in the panel
		return app.ErrNotFound
	case errors.Is(err, domain.ErrInvalidMessage):
		return app.Refuse("text is empty or too long")
	case errors.Is(err, requestkey.ErrInvalid):
		return app.Refuse("requestKey must be 8 to 64 letters, digits, - or _")
	}
	return err
}
