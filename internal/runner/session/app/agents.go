package app

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// AI CLI attempts (KIN-79): an assignment with adapter claude or codex runs the CLI through the Agents port. The
// CLI's output goes to files in the attempt's state directory, so a restarted runner reads on where the last one
// stopped (the process itself is adopted like any attempt's).

// AgentCommand is the CLI to run for an attempt: what the Launcher starts (in the attempt's sandbox, if any) with
// PromptFile on stdin, its output in the attempt's output files and Timeout enforced next to it (it holds across a
// runner restart).
type AgentCommand struct {
	Path       string
	Args       []string
	Env        []string
	Dir        string // the worktree
	PromptFile string // in the attempt's state directory, outside Dir
	Timeout    time.Duration
	// Unpack are the archives agent-exec unpacks before the CLI, only inside a sandbox (KIN-124).
	Unpack []string
	// Collect is the outbox agent-exec collects after the CLI (KIN-132; "" none).
	Collect string
	// TestsFile holds the test command agent-exec runs after a successful CLI (KIN-35; "" none), TestsTimeout bounds it.
	TestsFile    string
	TestsTimeout time.Duration
	// ResumeMissed: a chat turn's session to resume was not found, the CLI starts a fresh one (KIN-418).
	ResumeMissed bool
	// RuleFiles are the files the CLI loads as rules (KIN-437), for the attempt's report.
	RuleFiles domain.RuleFiles
	// Settings is what the run made of the agent settings (KIN-425), for the attempt's report.
	Settings domain.SettingsReport
}

// AgentFollow says where a follower sends what the CLI writes.
type AgentFollow struct {
	// From is the output already reported (after a restart): read again into the run's result, not sent again.
	From domain.OutputOffsets
	// OnEvent receives each parsed event beyond From, in order.
	OnEvent func(domain.AgentEvent)
	// Stdout and Stderr receive the raw output beyond From (the attempt's output streams, with backpressure).
	Stdout, Stderr io.Writer
	// OnThought receives the CLI's thinking (KIN-371), live only: what nobody took in time is lost. Nil: not wanted.
	OnThought func(thoughts.Piece)
	// Progress receives the offsets reported so far, now and then (to persist them for a restart).
	Progress func(domain.OutputOffsets)
	// Observe receives every parsed event, those read again after a restart too (KIN-418: the run's token budget
	// counts them all). Nil: not wanted.
	Observe func(domain.AgentEvent)
}

// AgentFollower follows one attempt's CLI output.
type AgentFollower interface {
	// Finish reads what is left once the process ended and returns the run's result (exit is how the attempt's
	// process ended, cancelled the executor's cancel reason).
	Finish(exit domain.Exit, cancelled string) domain.AgentResult
}

// Agents runs the AI CLIs (the cliagent adapters).
type Agents interface {
	// Prepare writes the prompt into the attempt's state directory dir, validates the request (req.PromptFile is
	// set by Prepare; an empty req.Workdir gets a working directory under dir) and returns the CLI's command in
	// permission mode p.
	Prepare(dir string, req domain.AgentRequest, prompt string, p domain.Permissions) (AgentCommand, error)
	// Follow starts following the output files of the attempt's CLI in dir.
	Follow(agent, dir string, h AgentFollow) (AgentFollower, error)
}

// SessionQuery names a CLI's native session of a task's run (KIN-418).
type SessionQuery struct {
	Project, Task string
	Agent         string
	Session       string
	// Dir is the attempt's state directory and Workdir the run's working directory ("": the one Agents.Prepare makes
	// under Dir); Confined: the run happens in the strict egress sandbox, which sees the task's session store only.
	Dir, Workdir string
	Confined     bool
	// Resumed (Forget): the chat turn continued the attempt's session instead of starting its own.
	Resumed bool
}

// SessionFinder lets a chat turn resume the session of its task's attempt (the cliagent session store and the CLIs'
// homes). Only a session an attempt of the task ran on this runner is ever resumed.
type SessionFinder interface {
	// Remember records that an attempt of the task (never a chat turn) ran q.Session in q.Workdir.
	Remember(q SessionQuery)
	// Resumable reports whether the chat turn q can resume q.Session; it may make the session resumable from the
	// turn's working directory (a CLI that keeps its sessions per directory gets a copy, removed by Forget).
	Resumable(q SessionQuery) bool
	// Forget removes what the chat turn q left in the CLI's session directory once it ended.
	Forget(q SessionQuery)
	// ForgetTask drops the task's records (its sessions were purged, KIN-239).
	ForgetTask(project, task string)
}

// ErrAgentLoggedOut: the CLI has no usable login for a sandboxed run (none configured, or the long-lived token
// expired); the attempt fails like a logged-out CLI (cli_limit, cause auth): the step is held and the owner alerted
// (KIN-83, KIN-86) until the operator runs `ai-runner cli-login`.
var ErrAgentLoggedOut = errors.New("the AI CLI is not logged in on this runner")

// ErrNoAgent: the runner has no CLI of the assigned agent (never installed, or removed after the Control Plane chose
// this runner: KIN-285). The attempt is held like one at a CLI limit, for NoAgentRetry, so the task does not fail.
var ErrNoAgent = errors.New("the AI CLI is not installed on this runner, or not on the PATH of its service")

// NoAgentRetry is when an attempt without its CLI may be tried again: longer than the runner needs to report that the
// CLI is gone (its poll and the least time between two capability reports), after which routing decides.
const NoAgentRetry = 2 * time.Minute

// AttachmentDeliverer puts an attempt's attachments into its state directory (KIN-124).
type AttachmentDeliverer interface {
	Deliver(ctx context.Context, dir string, list []domain.AttachmentRef) (domain.Delivered, error)
}
