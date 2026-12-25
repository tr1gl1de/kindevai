package protocol

// The task chat on the runner (KIN-416, KIN-418, KB KIN-A-18). A chat turn is an execution.assign with Role RoleChat:
// Step is the turn's id (never a plan step's: its attempts and tombstones are the turn's own), Fence the turn's fencing
// token, Prompt the context package with the question, Resume the attempt's native session to continue (when the
// runner cannot resume it, the CLI answers in a fresh session and AgentReport.ResumeMissed says so), Base the
// integration branch of a read-only worktree ("" none), TimeoutSec and MaxTokens the per-answer cap. The runner runs
// the CLI read-only whatever the prompt says (never the bypass, no test command, outbox, push or merge; such a chat
// assignment is refused), streams its text as execution.agent and ends with execution.completed (the answer in
// AgentReport.Result, masked and bounded) or execution.failed (FailureTimeout at the time limit, FailureBudget past
// the token budget, both with the usage so far). The Control Plane stores an answer only while the turn is RUNNING
// with the same fence (KIN-419).

// RoleChat is Assign.Role of a chat turn.
const RoleChat = "chat"

// CapabilityChat is advertised in Capabilities.Commands by a runner that runs chat turns (RoleChat, MaxTokens); it is
// not a command. A runner that predates it is never sent one.
const CapabilityChat = "execution.assign.chat"

// FailureBudget is Failure.Code of a run stopped because the tokens it spent passed Assign.MaxTokens. Tokens counted:
// input read anew, cache writes and output; cache reads are not (Claude per API message while it runs, Codex per
// turn).
const FailureBudget = "budget"

// MaxTokenBudget bounds Assign.MaxTokens.
const MaxTokenBudget int64 = 1 << 40

// Sendable reports whether a may go to a runner that advertised these commands: a chat turn (RoleChat) or a run with
// a token budget only to one that advertised CapabilityChat, and the panel's tools only to one that advertised
// CapabilityTools. An older runner would run a chat turn as an ordinary
// attempt that may write, with no token cap, so the Control Plane checks this before it sends one (KIN-419).
func (a Assign) Sendable(advertised []string) bool {
	if a.Tools != nil && !SupportsCommand(advertised, CapabilityTools) {
		return false
	}
	if a.Role != RoleChat && a.MaxTokens == 0 {
		return true
	}
	return SupportsCommand(advertised, CapabilityChat)
}
