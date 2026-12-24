package domain

import "time"

// AgentWrite is a task or comment an agent was asked to add to a tracker (KIN-649). It remembers the request, so the
// same one sent again adds nothing, and what became of it. Its texts are not kept here.
type AgentWrite struct {
	Key        string // of the request: the same request has the same key
	WriteKey   string // of the outbox message of the latest attempt
	Kind       AgentWriteKind
	ProjectID  string
	ActorID    string
	ActorLogin string
	IssueID    string // the task written to, or created
	Status     AgentWriteStatus
	Reason     string // why it was refused, or what holds a queued one back
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// AgentWriteKind is what is added.
type AgentWriteKind string

const (
	AgentCreate  AgentWriteKind = "create"
	AgentComment AgentWriteKind = "comment"
)

// AgentWriteStatus is what became of a request.
type AgentWriteStatus string

const (
	AgentQueued  AgentWriteStatus = "queued" // on its way to the tracker
	AgentApplied AgentWriteStatus = "applied"
	AgentRefused AgentWriteStatus = "refused"
)
