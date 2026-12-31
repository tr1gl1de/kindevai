// Package domain is the runner's session context (KIN-23): the assignments it accepts from the Control Plane, the
// attempts it runs as child processes and how an attempt's end is reported. Pure Go, no I/O.
package domain

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// ErrInvalidAssignment: a malformed assignment (ids, repository or scope).
	ErrInvalidAssignment = errors.New("invalid assignment")
	// ErrProjectNotAllowed: the runner's local project allowlist does not contain the assignment's project. The
	// runner checks this itself, so even an approved runner refuses another project's work.
	ErrProjectNotAllowed = errors.New("project is not allowed on this runner")
	// ErrUnknownAdapter: the runner has no adapter of that name.
	ErrUnknownAdapter = errors.New("unknown agent adapter")
)

// AdapterMock is the mock agent (no real CLI); AgentClaude and AgentCodex run the AI CLIs (KIN-32/KIN-79).
const AdapterMock = "mock"

// AdapterPublish pushes a step's reviewed work branch (KIN-36): no process runs, the runner pushes DiffHead to the
// step's feature branch with the assignment's token. Its role is RolePublisher.
const (
	AdapterPublish = "publish"
	RolePublisher  = "publisher"
)

var commitRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// MaxPrompt bounds an assignment's prompt/context package (protocol.MaxPromptBytes).
const MaxPrompt = 32 << 10

// DefaultAgentTimeout bounds a CLI run whose assignment names no timeout.
const DefaultAgentTimeout = 2 * time.Hour

// Mock scenarios (same names as on the wire).
const (
	ScenarioSuccess = "success"
	ScenarioFail    = "fail"
	ScenarioFlaky   = "flaky"
	ScenarioCrash   = "crash"
	ScenarioHang    = "hang"
	ScenarioGate    = "gate"
	ScenarioScope   = "scope"
)

var scenarios = []string{ScenarioSuccess, ScenarioFail, ScenarioFlaky, ScenarioCrash, ScenarioHang, ScenarioGate, ScenarioScope}

// MaxScopePaths bounds an assignment's scope.
const MaxScopePaths = 64

// Assignment is one attempt the Control Plane asks the runner to run (execution.assign).
type Assignment struct {
	Step       string
	Fence      int64
	Execution  string
	Task       string
	Project    string
	Repository string
	Scope      []string
	Adapter    string
	Scenario   string
	// Base is the branch the attempt's worktree starts from (KIN-29); empty: an empty working directory.
	Base string
	// Token is the short-lived git credential for Repository (KIN-28/KIN-29), held in memory only.
	Token Secret
	// OutputsToken authorizes uploading the attempt's agent artifacts (KIN-132); kept in the attempt's journal record
	// so a restarted runner still returns them.
	OutputsToken Secret
	// The AI CLI run (KIN-79; Adapter AgentClaude or AgentCodex): the model, the role the step runs as, the
	// prompt/context package, the native session id to resume, the permission bypass request and the run's timeout
	// (0: DefaultAgentTimeout).
	Model string
	Role  string
	// Tools is the panel's MCP server of an AI CLI run (KIN-648; nil: none).
	Tools             *PanelTools
	Prompt            string
	Resume            string
	BypassPermissions bool
	Timeout           time.Duration
	// TokenBudget stops the CLI run once the tokens it spent pass it (KIN-418, a chat turn's cap; 0: no budget).
	TokenBudget int64
	// The review loop (KIN-35): TestCommand runs with /bin/sh in the worktree after the CLI ended successfully (an
	// implementer); DiffBase..DiffHead is the work a reviewer reviews (its prompt gets the bounded diff; it runs
	// read-only).
	TestCommand string
	DiffBase    string
	DiffHead    string
	// BranchHead is the published head of the step's work branch (a CI fix round's implementer, KIN-106): the
	// workspace continues from it even when this runner's cache does not hold the branch.
	BranchHead string
	// Merge: a conflict resolution's implementer (KIN-389): the workspace merges the head of Base into the work
	// branch before the CLI starts and leaves the conflicts to it.
	Merge bool
	// CommitMessage is the neutral message of the commit of work the CLI leaves uncommitted (KIN-438; untrusted, the
	// workspace bounds it).
	CommitMessage string
	// BotIdentity is the GitHub App's bot (KIN-438): the commit identity when the runner has none of its own.
	BotIdentity GitIdentity
	// Attachments are the plan chat message's files (KIN-124): downloaded before the CLI starts.
	Attachments []AttachmentRef
	// Delivered is where they were put (set by the executor before the launch).
	Delivered Delivered
	// ForbiddenFiles are the task's plan chat attachments a publish attempt must not push (KIN-229).
	ForbiddenFiles []FileDigest
	// Reads are the project's other repositories the agent may read (KIN-329); Readable is what became of them (set by the
	// executor before the launch).
	Reads      []ReadRef
	ReadsEpoch uint64 // of the project when the assignment arrived (KIN-345)
	Readable   Reads
	// RepoRules are the repository's sanitised agent settings, read from the base's head (KIN-423; set by the executor
	// before the launch): the CLI gets them intersected with the machine's settings (KIN-424).
	RepoRules RepoRules
	// GitDir is the worktree's administrative directory (KIN-488; set by the executor before the launch, "" without a
	// workspace): Claude's git is pinned to it.
	GitDir string
	// Capabilities are the tools the step needs, as the Control Plane names them (untrusted names: only those of the
	// runner's closed list of SDKs can make it install anything), and SDKForbidden the project's Owner having turned
	// the install of a missing SDK off. SDK is what the attempt got (set by the executor before the launch).
	Capabilities []string
	SDKForbidden bool
	SDK          SDKSet
}

// FileDigest is a file by size and hex SHA-256 (KIN-229).
type FileDigest struct {
	SHA256 string
	Size   int64
}

// MaxForbiddenFiles bounds Assignment.ForbiddenFiles.
const MaxForbiddenFiles = 500

// RoleReviewer is the platform role of a reviewer attempt: its CLI runs read-only (KIN-35).
const RoleReviewer = "reviewer"

// ReadOnly reports an attempt whose CLI may only read (a reviewer, a chat turn): the CLI's read-only mode, never the
// bypass.
func (a Assignment) ReadOnly() bool { return a.Role == RoleReviewer || a.Chat() }

// MaxTestCommand bounds Assignment.TestCommand (bytes).
const MaxTestCommand = 500

var shaRe = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

// CLI reports an assignment run by an AI CLI (not the mock agent).
func (a Assignment) CLI() bool { return a.Adapter == AgentClaude || a.Adapter == AgentCodex }

// Publish reports an assignment that publishes the step's work branch (KIN-36).
func (a Assignment) Publish() bool { return a.Adapter == AdapterPublish }

// AgentTimeout is the CLI run's timeout.
func (a Assignment) AgentTimeout() time.Duration {
	if a.Timeout == 0 && a.Chat() {
		return DefaultChatTimeout
	}
	if a.Timeout == 0 {
		return DefaultAgentTimeout
	}
	return a.Timeout
}

// Secret is a credential that never formats in clear (logs, errors, JSON).
type Secret struct{ v string }

// NewSecret wraps s.
func NewSecret(s string) Secret { return Secret{s} }

// Reveal returns the credential.
func (s Secret) Reveal() string { return s.v }

// String redacts the credential.
func (Secret) String() string { return "[redacted]" }

// GoString redacts the credential.
func (Secret) GoString() string { return "[redacted]" }

// MarshalJSON redacts the credential.
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }

// Policy is the runner's local policy for assignments.
type Policy struct {
	// Projects is the allowlist of project ids (ai-runner run --projects). Empty: every project the Control Plane
	// granted the runner.
	Projects []string
}

var (
	idRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
)

func bad(field string) error { return fmt.Errorf("%w: %s", ErrInvalidAssignment, field) }

// CheckAssignment validates a and applies the runner's policy.
func CheckAssignment(a Assignment, p Policy) error {
	for name, v := range map[string]string{"step": a.Step, "execution": a.Execution, "task": a.Task, "project": a.Project} {
		if !idRe.MatchString(v) {
			return bad(name)
		}
	}
	if a.Fence < 1 {
		return bad("fence")
	}
	if !repoRe.MatchString(a.Repository) || strings.Contains(a.Repository, "..") {
		return bad("repository")
	}
	if len(a.Scope) > MaxScopePaths {
		return bad("scope")
	}
	for _, s := range a.Scope {
		if !scopePath(s) {
			return bad("scope")
		}
	}
	switch {
	case a.CLI():
		if err := checkAgent(a); err != nil {
			return err
		}
	case a.Publish():
		if a.Role != RolePublisher || a.Base == "" || !commitRe.MatchString(a.DiffHead) || a.DiffBase != "" ||
			a.Model != "" || a.Prompt != "" || a.Resume != "" || a.BypassPermissions || a.Timeout != 0 ||
			a.TestCommand != "" || a.Scenario != "" || a.BranchHead != "" || a.Merge {
			return bad("publish assignment")
		}
	case a.Adapter != AdapterMock:
		return fmt.Errorf("%w: %q", ErrUnknownAdapter, a.Adapter)
	case a.Model != "" || a.Prompt != "" || a.Resume != "" || a.BypassPermissions || a.Timeout != 0 || a.TestCommand != "" ||
		a.DiffBase != "" || a.DiffHead != "" || a.BranchHead != "" || a.Merge:
		return bad("agent fields for the mock agent")
	case a.Scenario != "" && !slices.Contains(scenarios, a.Scenario):
		return bad("scenario")
	}
	if a.Role != "" && !idRe.MatchString(a.Role) {
		return bad("role")
	}
	if err := checkChat(a); err != nil {
		return err
	}
	if err := checkBypassRole(a); err != nil {
		return err
	}
	if err := checkTokenBudget(a); err != nil {
		return err
	}
	if err := checkAttachments(a); err != nil {
		return err
	}
	if err := checkForbiddenFiles(a); err != nil {
		return err
	}
	if len(a.Reads) > MaxReads || len(a.Reads) > 0 && !a.CLI() {
		return bad("repositories to read")
	}
	if len(p.Projects) > 0 && !slices.Contains(p.Projects, a.Project) {
		return fmt.Errorf("%w: %s", ErrProjectNotAllowed, a.Project)
	}
	return nil
}

// checkAgent validates a CLI assignment's run fields (the rest is AgentRequest.Check's, before the launch).
func checkAgent(a Assignment) error {
	switch {
	case a.Scenario != "":
		return bad("scenario")
	case strings.TrimSpace(a.Prompt) == "" || len(a.Prompt) > MaxPrompt || !utf8.ValidString(a.Prompt):
		return bad("prompt")
	case a.Model != "" && !modelRe.MatchString(a.Model):
		return bad("model")
	case a.Resume != "" && !sessionRe.MatchString(a.Resume):
		return bad("session id")
	case a.Timeout < 0 || a.Timeout > MaxAgentTimeout:
		return bad("timeout")
	case a.TestCommand != "" && (a.ReadOnly() || len(a.TestCommand) > MaxTestCommand || !utf8.ValidString(a.TestCommand) ||
		strings.ContainsFunc(a.TestCommand, func(r rune) bool { return r < 0x20 || r == 0x7f })):
		return bad("test command")
	case (a.DiffBase == "") != (a.DiffHead == "") || a.DiffBase != "" && (!shaRe.MatchString(a.DiffBase) || !shaRe.MatchString(a.DiffHead)):
		return bad("diff range")
	case a.BranchHead != "" && (a.Base == "" || a.ReadOnly() || !shaRe.MatchString(a.BranchHead)):
		return bad("branch head")
	case a.Merge && (a.Base == "" || a.ReadOnly() || a.DiffBase != ""):
		return bad("merge")
	}
	return nil
}

func scopePath(s string) bool {
	if s == "" || len(s) > 512 || strings.HasPrefix(s, "/") || strings.Contains(s, "\\") ||
		strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return false
	}
	c := path.Clean(s)
	return c != ".." && !strings.HasPrefix(c, "../")
}

// ScenarioOrDefault is the mock scenario to run (success when none is given).
func (a Assignment) ScenarioOrDefault() string {
	if a.Scenario == "" {
		return ScenarioSuccess
	}
	return a.Scenario
}

// Exit is how an attempt's process ended.
type Exit struct {
	Code     int
	Signaled bool // killed by a signal
	Lost     bool // adopted after a runner restart and ended without leaving a result
}

// Outcome is the attempt's result: ok (execution.completed) or the failure reason (execution.failed). An attempt
// the runner cancelled always fails with the cancel reason, whatever its exit.
func Outcome(e Exit, cancelled string) (ok bool, reason string) {
	switch {
	case cancelled != "":
		return false, "cancelled: " + cancelled
	case e.Lost:
		return false, "process lost: it ended while the runner was not watching and left no result"
	case e.Signaled:
		return false, "killed by a signal"
	case e.Code != 0:
		return false, fmt.Sprintf("exit status %d", e.Code)
	}
	return true, ""
}

// Record is the on-disk journal entry of a running attempt. It outlives a runner restart, so the runner adopts a
// process that is still alive (or reports its result) instead of starting a second one.
type Record struct {
	Step      string `json:"step"`
	Fence     int64  `json:"fence"`
	Execution string `json:"execution"`
	Project   string `json:"project"`
	// Task is the attempt's task (KIN-115: a restarted runner watches the task's CLI session store again); empty in
	// records written before.
	Task     string `json:"task,omitempty"`
	Scenario string `json:"scenario"`
	Workdir  string `json:"workdir,omitempty"` // the attempt's git worktree (KIN-29); empty: its journal directory
	// Preparing: the attempt has a workspace to prepare (KIN-71), in the background after the assignment was
	// acknowledged; with no Workdir yet, a restart interrupted the preparation.
	Preparing bool `json:"preparing,omitempty"`
	PID       int  `json:"pid,omitempty"` // 0 until the process was launched
	PGID      int  `json:"pgid,omitempty"`
	// Start is the process's start time as the kernel reports it (KIN-64): with PID it identifies the process, so
	// a pid reused by another process is never adopted. Empty for records written before KIN-64 or where the
	// system does not report it (adoption then relies on the pid leading PGID).
	Start string `json:"start,omitempty"`
	// Reserved is the highest attempt event sequence number the attempt may have used: a resumed stream continues
	// after it, so no event number is reused (the Control Plane stores each one once).
	Reserved int64 `json:"reserved"`
	// Agent is the AI CLI running the attempt (KIN-79; empty: the mock agent) and Output how far its output files
	// were reported: after a restart they are read again from the start (for the run's result) and reported only
	// beyond these offsets.
	Agent  string        `json:"agent,omitempty"`
	Output OutputOffsets `json:"output,omitzero"`
	// Sandbox is the strict egress sandbox the attempt runs in (KIN-81; nil: none): a restarted runner serves its
	// proxy adapter again at Endpoint, with the profile of (Project, Role), or stops the attempt.
	Sandbox *SandboxRef `json:"sandbox,omitempty"`
	// OutputsToken is the attempt's artifact upload token (KIN-132; "" none: the attempt has no outbox), kept so a
	// restarted runner still returns its files (the journal is the runner's own, 0600); Outputs is how far they were
	// returned.
	OutputsToken string         `json:"outputsToken,omitempty"`
	Outputs      *OutputsResult `json:"outputs,omitempty"`
	// TokenBudget is the CLI run's token budget (KIN-418; 0 none): a restarted runner keeps enforcing it.
	TokenBudget int64 `json:"tokenBudget,omitempty"`
	// The CLI run's session (KIN-418): AgentDir is its working directory; Chat marks a chat turn (its session is not
	// remembered for later turns and what it left in the CLI's session directory goes at its end); Resumed: it continues
	// a session; ResumeMissed: the session to resume was not found, the CLI runs a fresh one (for the report).
	AgentDir string `json:"agentDir,omitempty"`
	// AgentState is the attempt's state directory, where a CLI with a home of its own per run (Codex, KIN-455) left
	// its session.
	AgentState   string `json:"agentState,omitempty"`
	Chat         bool   `json:"chat,omitempty"`
	Resumed      bool   `json:"resumed,omitempty"`
	ResumeMissed bool   `json:"resumeMissed,omitempty"`
	// RuleFiles are the files the CLI loaded as rules (KIN-437), for the report.
	RuleFiles *RuleFiles `json:"ruleFiles,omitempty"`
}

// SandboxRef names an attempt's strict egress sandbox in its journal record.
type SandboxRef struct {
	Endpoint string `json:"endpoint"` // the proxy adapter's socket, the sandbox's only way out
	Role     string `json:"role"`     // the CLI role the network profile was chosen for
	Profile  string `json:"profile"`  // the fingerprint of that profile: reattached only while it is unchanged
}

// OutputOffsets are byte offsets in an AI CLI's stdout and stderr files.
type OutputOffsets struct {
	Stdout int64 `json:"stdout,omitempty"`
	Stderr int64 `json:"stderr,omitempty"`
}

// checkForbiddenFiles validates a publish assignment's forbidden files (KIN-229): only a publish attempt carries
// them, bounded, each a lowercase hex SHA-256 of a non-empty file.
func checkForbiddenFiles(a Assignment) error {
	if len(a.ForbiddenFiles) == 0 {
		return nil
	}
	if !a.Publish() || len(a.ForbiddenFiles) > MaxForbiddenFiles {
		return bad("forbidden files")
	}
	for _, f := range a.ForbiddenFiles {
		if f.Size < 1 || !sha256Re.MatchString(f.SHA256) {
			return bad("forbidden file")
		}
	}
	return nil
}
