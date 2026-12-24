// Package notify implements the workflow's TaskNotifier with the outbox (KIN-62, KIN-144): a task lifecycle event
// enqueues one telegram.task_event in the use case's own transaction. The Alert Center handles it, fans it out to
// the task's audience and groups it with the task's other events; the key task/<id>/<event>/<seq> makes it
// idempotent.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Outbox events of task notifications. TopicTaskFinished is the KIN-62 event, still handled for messages queued
// before KIN-144.
const (
	Adapter           = "telegram"
	TopicTaskEvent    = "telegram.task_event"
	TopicTaskFinished = "telegram.task_finished"
	// TopicDecisionClosed: a decision request that waited for the owner closed (KIN-498).
	TopicDecisionClosed = "telegram.decision_closed"
)

// Event is the payload's event: numbers and codes only, a finished task's summary (KIN-390) and a decision request's
// question (KIN-482).
type Event struct {
	Kind        string   `json:"kind"`
	PullRequest int      `json:"pullRequest,omitempty"`
	Base        string   `json:"base,omitempty"` // KIN-292
	Revision    int      `json:"revision,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	Count       int      `json:"count,omitempty"`
	Names       []string `json:"names,omitempty"`
	Auto        []string `json:"auto,omitempty"`      // KIN-291
	Artifacts   []string `json:"artifacts,omitempty"` // KIN-134: the artifact ids, for the bot to send the files
	Summary     string   `json:"summary,omitempty"`   // KIN-390: the agent's words for the person, plain text only
	Question    string   `json:"question,omitempty"`  // KIN-482: the agent's decision question, plain text only
	// KIN-611: merged on GitHub at another commit than the checked one.
	Unchecked []UncheckedMerge `json:"unchecked,omitempty"`
	// KIN-498: the request, its options (the agent's labels, defanged) and whether a chat may offer them as buttons.
	DecisionID string   `json:"decisionId,omitempty"`
	Options    []Option `json:"options,omitempty"`
	InChat     bool     `json:"inChat,omitempty"`
}

// UncheckedMerge is a pull request with the commit that was checked and the one that was merged.
type UncheckedMerge struct {
	PullRequest int    `json:"pullRequest"`
	Checked     string `json:"checked"`
	Merged      string `json:"merged"`
}

// Option is a decision request's option as a chat shows it.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ClosedPayload is the outbox event of TopicDecisionClosed: how the request ended (KIN-498).
type ClosedPayload struct {
	DecisionID string    `json:"decisionId"`
	TaskID     string    `json:"taskId"`
	State      string    `json:"state"`           // answered, expired, cancelled
	Label      string    `json:"label,omitempty"` // answered: the chosen option's label, defanged
	By         string    `json:"by,omitempty"`    // answered: the login of who answered
	Channel    string    `json:"channel,omitempty"`
	Words      bool      `json:"words,omitempty"` // answered in the owner's own words (KIN-515)
	At         time.Time `json:"at"`
}

// Payload is the outbox event: ids, the title (the handler clips it for the chat) and the event.
type Payload struct {
	TaskID       string   `json:"taskId"`
	ProjectID    string   `json:"projectId"`
	Title        string   `json:"title"`
	CreatedBy    string   `json:"createdBy"`
	Event        Event    `json:"event"`
	Participants []string `json:"participants,omitempty"`
}

// Outbox stores outgoing messages in the caller's transaction.
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// Notifier is the workflow app's TaskNotifier.
type Notifier struct{ Outbox Outbox }

// Key is the idempotency key of a task's event.
func Key(taskID string, e app.TaskEvent) string {
	return "task/" + taskID + "/" + string(e.Kind) + "/" + e.Seq
}

// clean is free text as it may be queued: plain (nothing a chat would link) and without credential shapes, which the
// outbox refuses — that refusal would roll back the transition being announced (KIN-635).
func clean(s string) string { return redact.Outbound(plaintext.Defang(s)) }

// TaskEvent enqueues the event.
func (n Notifier) TaskEvent(ctx context.Context, t domain.Task, e app.TaskEvent) error {
	ev := Event{Kind: string(e.Kind), PullRequest: e.PullRequest, Base: e.Base, Revision: e.Revision, Reason: e.Reason,
		Count: e.Count, Auto: e.Auto, Artifacts: e.Artifacts, Summary: clean(e.Summary), Question: clean(e.Question)}
	for _, name := range e.Names {
		ev.Names = append(ev.Names, redact.Outbound(name))
	}
	for _, u := range e.Unchecked {
		ev.Unchecked = append(ev.Unchecked, UncheckedMerge(u))
	}
	if d := e.Decision; d != nil {
		ev.DecisionID, ev.InChat = d.ID, d.InChat
		for _, o := range d.Options {
			ev.Options = append(ev.Options, Option{ID: o.ID, Label: clean(o.Label)})
		}
	}
	b, err := json.Marshal(Payload{TaskID: t.ID, ProjectID: t.ProjectID, Title: redact.Outbound(t.Title), CreatedBy: t.CreatedBy,
		Event: ev, Participants: e.Participants})
	if err != nil {
		return err
	}
	if err := n.Outbox.Enqueue(ctx, messaging.Message{Adapter: Adapter, Topic: TopicTaskEvent, Key: Key(t.ID, e),
		Payload: b}); err != nil {
		return fmt.Errorf("enqueueing task notification: %w", err)
	}
	return nil
}

// DecisionClosed enqueues the closing of a request, once per request.
func (n Notifier) DecisionClosed(ctx context.Context, e app.DecisionClosed) error {
	b, err := json.Marshal(ClosedPayload{DecisionID: e.DecisionID, TaskID: e.TaskID, State: string(e.State),
		Label: clean(e.Label), By: e.By, Channel: e.Channel, Words: e.Words, At: e.At.UTC()})
	if err != nil {
		return err
	}
	if err := n.Outbox.Enqueue(ctx, messaging.Message{Adapter: Adapter, Topic: TopicDecisionClosed,
		Key: "decision/" + e.DecisionID + "/closed", Payload: b}); err != nil {
		return fmt.Errorf("enqueueing decision closing: %w", err)
	}
	return nil
}
