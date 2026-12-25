package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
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

// ChatSettings is what a chat turn takes from operator settings it does not load (KIN-655): Keep are keys of the
// settings JSON, Env the variables of their "env".
type ChatSettings struct {
	Keep map[string]json.RawMessage
	Env  []string
}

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

// RoleImplementer is the platform role of an implementer attempt, the only one that may ask for the bypass (KIN-479).
const RoleImplementer = "implementer"

// checkBypassRole allows the permission bypass for an implementer only (KIN-479): a reviewer, a planner, a chat turn, an
// empty or an unknown role asking for it is a bug or an attack, refused rather than downgraded silently. The Control
// Plane has named the implementer role on every CLI assignment since KIN-33, before it ever set the bypass.
func checkBypassRole(a Assignment) error {
	if a.BypassPermissions && a.Role != RoleImplementer {
		return bad("permission bypass for role " + strconv.Quote(a.Role))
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
