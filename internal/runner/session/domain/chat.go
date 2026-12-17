package domain

import (
	"fmt"
	"time"
)

// The task chat on the runner (KIN-416, KIN-418): the Control Plane sends a chat turn as an execution.assign of role
// RoleChat (Step is the turn's id, Fence its fencing token). The CLI answers read-only whatever the question says:
// Claude in its read-only mode, Codex with --sandbox read-only, never the bypass, no test command, no outbox, no push or
// merge; its worktree (when the turn has a Base) is a read-only workspace whose end commits nothing. The answer is the
// run's result (execution.completed, AgentReport.Result) and its text events stream as execution.agent, masked like
// every attempt's output. The per-answer cap is enforced here: the run is killed at its timeout and stopped once the
// tokens it spent pass its TokenBudget (FailureBudget).

// RoleChat is the platform role of a chat turn (protocol.RoleChat).
const RoleChat = "chat"

// DefaultChatTimeout bounds a chat turn whose assignment names no timeout (the owner's default cap, KIN-417).
const DefaultChatTimeout = 5 * time.Minute

// MaxTokenBudget bounds Assignment.TokenBudget.
const MaxTokenBudget int64 = 1 << 40

// FailureBudget: the run spent more tokens than its budget and was stopped (KIN-418).
const FailureBudget FailureCode = "budget"

// Chat reports a chat turn (KIN-418).
func (a Assignment) Chat() bool { return a.Role == RoleChat }

// checkChat refuses a chat turn that asks for anything beyond reading: the Control Plane never sends one, so such an
// assignment is a bug or an attack, never something to downgrade silently.
func checkChat(a Assignment) error {
	switch {
	case !a.Chat():
		return nil
	case !a.CLI():
		return bad("chat without an AI CLI")
	case a.BypassPermissions || a.TestCommand != "" || a.BranchHead != "" || a.Merge || a.DiffBase != "" || len(a.Scope) > 0:
		return bad("chat asks for more than reading")
	}
	return nil
}

// checkReadOnlyBypass refuses a reviewer that asks for the permission bypass (KIN-479): a read-only run never gets it
// and the Control Plane never asks for it, so it is not downgraded silently either.
func checkReadOnlyBypass(a Assignment) error {
	if a.Role == RoleReviewer && a.BypassPermissions {
		return bad("reviewer asks for the permission bypass")
	}
	return nil
}

func checkTokenBudget(a Assignment) error {
	if a.TokenBudget < 0 || a.TokenBudget > MaxTokenBudget || a.TokenBudget > 0 && !a.CLI() {
		return bad("token budget")
	}
	return nil
}

// SpentTokens are the tokens a run's usage counts against its budget: what the model read anew and wrote. Cache reads
// are left out (a resumed session re-reads its whole context on every turn at a fraction of the price). Claude
// reports its input without the cached part, Codex with it.
func SpentTokens(agent string, u Usage) int64 {
	in := u.InputTokens + u.CacheWriteTokens
	if agent == AgentCodex {
		in = max(0, u.InputTokens-u.CacheReadTokens) // Codex reports no cache writes
	}
	return in + u.OutputTokens
}

// TokenBudget folds a run's events into the tokens it spent and tells when they pass Limit (0: no limit). EventUsage
// adds a step's usage; EventResult carries the run's total so far, which never counts twice.
type TokenBudget struct {
	Limit int64
	Agent string
	spent int64
}

// Observe folds e in and reports whether the run is now over its budget.
func (b *TokenBudget) Observe(e AgentEvent) bool {
	if e.Usage != nil {
		switch e.Kind {
		case EventUsage:
			b.spent += SpentTokens(b.Agent, *e.Usage)
		case EventResult:
			b.spent = max(b.spent, SpentTokens(b.Agent, *e.Usage))
		}
	}
	return b.Limit > 0 && b.spent > b.Limit
}

// Spent is what the run spent so far.
func (b *TokenBudget) Spent() int64 { return b.spent }

// Reason is the failure reason of a run stopped at its budget.
func (b *TokenBudget) Reason() string {
	return fmt.Sprintf("token budget exceeded: %d of %d tokens", b.spent, b.Limit)
}
