package domain

// AI CLI sessions (KIN-32, KB KIN-A-16/KIN-A-21): what the runner asks of a Claude Code or Codex CLI run, the
// permission mode it may use, the events parsed from the CLI's machine-readable output and how a run ends.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The AI CLIs the runner drives (ZCode is post-MVP, KB KIN-A-11).
const (
	AgentClaude = "claude"
	AgentCodex  = "codex"
)

var (
	// ErrInvalidAgentRequest: a malformed CLI run request.
	ErrInvalidAgentRequest = errors.New("invalid agent request")
)

// MaxAgentTimeout bounds one CLI run.
const MaxAgentTimeout = 24 * time.Hour

// AgentRequest is one CLI run. Every value that reaches the CLI's argv is validated here; the prompt never does (it
// is read by the CLI from stdin, from a file outside the workspace).
type AgentRequest struct {
	Agent string
	// Workdir is the attempt's worktree (absolute): the CLI's working directory.
	Workdir string
	// PromptFile is the prompt/context package (absolute), kept outside Workdir so the agent cannot see or alter it.
	PromptFile string
	// Resume is the native session id to continue; empty starts a new session.
	Resume string
	// Project and Task are the task the run belongs to (KIN-455): a CLI whose session directory is the attempt's own
	// (Codex) gets a copy of the session it resumes only when an attempt of this task ran it. Never on the command line.
	Project, Task string
	// Model is the CLI's model name or alias; empty: the CLI's default.
	Model string
	// BypassPermissions asks for the CLI's permission bypass (the owner's switch; implementers only, inside the sandbox when one is enabled).
	BypassPermissions bool
	// Timeout bounds the run (wall clock); the process group is stopped when it passes.
	Timeout time.Duration
	// TestCommand is run with /bin/sh in Workdir after the CLI succeeded (KIN-35; "" none), within TestsTimeout
	// (0: the default).
	TestCommand  string
	TestsTimeout time.Duration
	// AddDirs are directories outside Workdir the CLI may read (the attempt's attachments, KIN-124); Images are image
	// files among them handed to a CLI that takes images on its command line (Codex, new sessions only).
	AddDirs []string
	Images  []string
	// ReadDirs are directories outside Workdir the CLI may read but never edit (copies of other repositories, KIN-329).
	ReadDirs []string
	// Unpack are archives among them that agent-exec unpacks inside the sandbox before the CLI: only a Confined run.
	Unpack []string
	// Outputs is the attempt's outbox (KIN-132; "" none): outside Workdir, writable for the CLI (Claude's added
	// directory, Codex's writable root), named in $KINDEV_OUTPUTS and collected by agent-exec after the CLI.
	Outputs string
	// GitDir is the worktree's administrative directory in the runner's mirror (KIN-488; "" none: Workdir is no git
	// worktree of the platform's). Claude runs outside the bypass get git pinned to it (GIT_DIR, GIT_WORK_TREE).
	GitDir string
	// GitRepositories are the project's "owner/name" repositories (KIN-495): the attempt's and the ones it reads. In
	// safe mode a tool's git gets the operator's credentials only for them and the runner's allowlist.
	GitRepositories []string
	// Identity is the attempt's commit identity (KIN-438): the CLI's git commits are by it (GIT_AUTHOR_*,
	// GIT_COMMITTER_*); zero: git's own.
	Identity GitIdentity
	// ShowThinking asks the CLI for a readable summary of its thinking (KIN-371). It changes neither the model nor its
	// effort; the thinking goes to AgentFollow.OnThought only.
	ShowThinking bool
	// StreamAnswer asks the CLI to print its answer while it writes it (KIN-420, a chat turn whose answer is shown live);
	// the pieces go to AgentFollow.OnThought only, the output keeps the complete text.
	StreamAnswer bool
	// Confined: the run happens in the strict egress sandbox, where the CLI sees only copies of its login files and
	// the runner's token (KIN-86); without one it cannot log in, so the run is refused before it starts.
	Confined bool
	// PathDirs are directories put on the CLI's PATH after the adapter's own (absolute, in this order): where the
	// runner found the step tools beside its service's PATH and the SDKs of its data directory (SDKSet). The runner
	// chooses them, never a task. Anything else is left out.
	PathDirs []string
	// Repo are the repository's sanitised agent settings, read from the base's head (KIN-423); Rules are what the CLI
	// gets of them (KIN-424): the adapter sets Rules = EffectiveRules(Repo; the machine's settings in the CLI's HOME).
	Repo  RepoRules
	Rules AgentRules
	// What the CLI loads besides its own user settings (KIN-437), set by the adapter: Ext are the operator's hooks and
	// MCP servers the run may use (the runner's opt-in cut by the floor, AgentExtensions.For); MCPConfig is Claude's
	// file of the operator's MCP servers ("" none) and CodexMCPServers the machine's Codex servers to switch off when
	// Ext.MCP is off. MemoryDir is a copy of the repository's CLAUDE.md and .claude/rules for Claude (an added
	// directory; "" none) and SkillsPlugin its skills and agents (KIN-449), sanitised, as a Claude plugin ("" none); Copied lists what was
	// copied into them, or why a file was not (KIN-437 review: the worktree itself is never an added directory).
	Ext             AgentExtensions
	MCPConfig       string
	CodexMCPServers []string
	MemoryDir       string
	SkillsPlugin    string
	Copied          []RuleFile
	// WorkdirResolved is Workdir with its symlinks resolved, set by the adapter: Codex is told that both name an
	// untrusted project (KIN-426).
	WorkdirResolved string
	// CodexHome is the attempt's own CODEX_HOME (KIN-426; "" none), outside Workdir: the adapter builds it from the
	// operator's (a config.toml that trusts no project, links to the login, sessions and the operator's rules).
	CodexHome string
	// Tools is the panel's MCP server of this run (KIN-648; nil: none).
	Tools *PanelTools
	// Chat is a chat turn (KIN-654): a read-only run that reads text other people wrote, so the CLI gets a fixed, short
	// list of its own tools and none of the operator's MCP servers. CodexFeatures are the features the installed Codex
	// knows of, set by the adapter: the ones it switches off.
	Chat          bool
	CodexFeatures []string
	// UserSettings, set by the adapter on a Claude chat turn, says the operator's user settings widen what may be read
	// (KIN-655): they are not loaded, only what is kept of them.
	UserSettings *ChatSettings
}

var (
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	modelRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]{0,127}$`)
)

func badRequest(field string) error { return fmt.Errorf("%w: %s", ErrInvalidAgentRequest, field) }

// Check validates the request.
func (r AgentRequest) Check() error {
	if r.Agent != AgentClaude && r.Agent != AgentCodex {
		return badRequest("agent")
	}
	if !path.IsAbs(r.Workdir) {
		return badRequest("workdir")
	}
	if !path.IsAbs(r.PromptFile) || Within(r.PromptFile, r.Workdir) {
		return badRequest("prompt file")
	}
	if r.Resume != "" && !sessionRe.MatchString(r.Resume) {
		return badRequest("session id")
	}
	if r.Model != "" && !modelRe.MatchString(r.Model) {
		return badRequest("model")
	}
	if r.Timeout <= 0 || r.Timeout > MaxAgentTimeout {
		return badRequest("timeout")
	}
	if r.Rules.Check() != nil {
		return badRequest("rules")
	}
	if r.Tools != nil {
		if err := r.Tools.Check(); err != nil {
			return err
		}
	}
	for _, d := range r.AddDirs {
		if !argPath(d, false) || Within(d, r.Workdir) || Within(r.Workdir, d) {
			return badRequest("added directory")
		}
	}
	for _, d := range r.ReadDirs { // it becomes a permission rule, which reads wildcards
		if !argPath(d, true) || strings.ContainsAny(d, "*?[]{}()!\\\"'`") || Within(d, r.Workdir) || Within(r.Workdir, d) {
			return badRequest("directory to read")
		}
	}
	if len(r.Unpack) > MaxAttachments || len(r.Unpack) > 0 && !r.Confined {
		return badRequest("unpack")
	}
	for _, p := range r.Unpack {
		if !argPath(p, false) || !withinAny(p, r.AddDirs) {
			return badRequest("unpack")
		}
	}
	if r.Outputs != "" && (!argPath(r.Outputs, true) || strings.ContainsAny(r.Outputs, `"\\`) ||
		Within(r.Outputs, r.Workdir) || Within(r.Workdir, r.Outputs)) {
		return badRequest("outputs")
	}
	if r.GitDir != "" && (!argPath(r.GitDir, false) || Within(r.GitDir, r.Workdir) || Within(r.Workdir, r.GitDir)) {
		return badRequest("git directory")
	}
	if !validGitRepositories(r.GitRepositories) {
		return badRequest("git repositories")
	}
	if len(r.Images) > MaxAttachments {
		return badRequest("images")
	}
	for _, p := range r.Images {
		if !argPath(p, true) || !withinAny(p, r.AddDirs) {
			return badRequest("image")
		}
	}
	return nil
}

// argPath: an absolute, clean path that is safe as a CLI argument (no control characters) and, for a list item, has
// no comma.
func argPath(p string, listItem bool) bool {
	return path.IsAbs(p) && path.Clean(p) == p && len(p) <= 4096 &&
		!strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || listItem && r == ',' })
}

func withinAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if Within(p, d) && p != d {
			return true
		}
	}
	return false
}

// Within reports whether p is dir or inside it (both absolute; lexical).
func Within(p, dir string) bool {
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// Permissions is how a CLI handles its tool permissions.
type Permissions string

const (
	// PermissionsSafe: the CLI's own permission/approval-safe mode (edits in the workspace, nothing that would
	// prompt; Codex keeps its own sandbox).
	PermissionsSafe Permissions = "safe"
	// PermissionsBypass: --dangerously-skip-permissions / --dangerously-bypass-approvals-and-sandbox.
	PermissionsBypass Permissions = "bypass"
	// PermissionsReadOnly: the CLI may read but not write or run commands (a reviewer, KIN-35); never the bypass.
	PermissionsReadOnly Permissions = "read-only"
)

// ChoosePermissions decides the run's permission mode (KIN-513, KB KIN-A-21): the bypass whenever the owner asked
// for it, with or without the strict-egress sandbox (the sandbox is an optional extra; a sandbox the owner did
// enable is enforced elsewhere, fail-closed, whatever the permission mode). A reviewer's read-only mode is applied by the caller afterwards.
func ChoosePermissions(bypass bool) Permissions {
	if bypass {
		return PermissionsBypass
	}
	return PermissionsSafe
}

// EventKind is the kind of a parsed CLI event.
type EventKind string

const (
	EventSession EventKind = "session"  // the native session started (id, model, CLI version)
	EventText    EventKind = "text"     // assistant text
	EventToolUse EventKind = "tool_use" // the agent called a tool
	// EventToolResult is what a tool call gave back (KIN-497): ToolID names the call, Text is its output (bounded),
	// Failed says the tool reported an error.
	EventToolResult EventKind = "tool_result"
	EventUsage      EventKind = "usage"    // token usage of a turn (cumulative ones come with EventResult)
	EventResult     EventKind = "result"   // the final result (text and the run's total usage)
	EventFailure    EventKind = "failure"  // the CLI reported an error
	EventRetrying   EventKind = "retrying" // the CLI retries an API call
)

// Bounds of event fields: an event is a summary, the raw output is streamed separately.
const (
	MaxEventText    = 16 << 10
	MaxToolInput    = 2 << 10
	MaxToolOutput   = 2 << 10 // sent; parsers keep up to MaxEventText so that masking sees a secret whole before the cut
	MaxErrorMessage = 1 << 10
)

// AgentEvent is one event of the common model both CLIs' output is parsed into.
type AgentEvent struct {
	Kind    EventKind     `json:"kind"`
	Session string        `json:"session,omitempty"`
	Model   string        `json:"model,omitempty"`
	Version string        `json:"version,omitempty"`
	Text    string        `json:"text,omitempty"`
	Tool    string        `json:"tool,omitempty"`
	Input   string        `json:"input,omitempty"`  // the tool input as JSON, truncated
	ToolID  string        `json:"toolId,omitempty"` // tool_use, tool_result: the call's id as the CLI gave it
	Failed  bool          `json:"failed,omitempty"` // tool_result: the tool reported an error
	Usage   *Usage        `json:"usage,omitempty"`
	Failure *AgentFailure `json:"failure,omitempty"`
}

// Usage is the token usage and cost of a run (what the CLI reports; Codex reports no cost).
type Usage struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
	Turns            int     `json:"turns"`
	DurationMS       int64   `json:"durationMs"`
}

// Add accumulates o into u.
func (u *Usage) Add(o Usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheReadTokens += o.CacheReadTokens
	u.CacheWriteTokens += o.CacheWriteTokens
	u.CostUSD += o.CostUSD
	u.Turns += o.Turns
	u.DurationMS += o.DurationMS
}

// FailureCode is the typed outcome of a failed run.
type FailureCode string

const (
	// FailureCLILimit: the CLI hit its subscription/rate limit or is logged out; the step is BLOCKED(cli_limit)
	// until the Owner acts or the limit resets, it is not retried as a code failure.
	FailureCLILimit  FailureCode = "cli_limit"
	FailureCLI       FailureCode = "cli_error" // the CLI failed otherwise
	FailureTimeout   FailureCode = "timeout"   // the run's timeout passed
	FailureCancelled FailureCode = "cancelled" // the run was cancelled
)

// Causes of FailureCLILimit.
const (
	CauseRateLimit = "rate_limit"
	CauseAuth      = "auth"
	CauseBilling   = "billing" // the subscription/billing refuses the request
)

// AgentFailure is why a run failed.
type AgentFailure struct {
	Code     FailureCode `json:"code"`
	Cause    string      `json:"cause,omitempty"`
	Message  string      `json:"message,omitempty"`
	ResetsAt time.Time   `json:"resetsAt,omitzero"` // when a rate limit resets, if the CLI said so
}

// Reason is the failure as one line: "<code>[: <cause>][: <message>]".
func (f AgentFailure) Reason() string {
	parts := []string{string(f.Code)}
	if f.Cause != "" {
		parts = append(parts, f.Cause)
	}
	if f.Message != "" {
		parts = append(parts, f.Message)
	}
	return strings.Join(parts, ": ")
}

var (
	authRe = regexp.MustCompile(`(?i)not logged in|run /login|log ?in again|sign in again|401 unauthori[sz]ed|` +
		`invalid api key|authentication (failed|error|required)|oauth token (has )?expired|token (has )?expired|` +
		`could not be refreshed`)
	rateRe = regexp.MustCompile(`(?i)rate.?limit(ed| reached| exceeded)|usage limit|hit your (usage )?limit|` +
		`limit reached|429 too many requests|status:? 429\b|quota exceeded`)
)

// ClassifyCLIError maps a CLI error message to a failure: logged out or rate/usage limited is cli_limit, anything
// else cli_error. Only error texts are classified, never assistant or tool output.
func ClassifyCLIError(msg string) (FailureCode, string) {
	switch {
	case authRe.MatchString(msg):
		return FailureCLILimit, CauseAuth
	case rateRe.MatchString(msg):
		return FailureCLILimit, CauseRateLimit
	}
	return FailureCLI, ""
}

// Truncate cuts s to at most n bytes on a rune boundary, marking the cut with "…".
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}

// End is how the CLI process ended, as the adapter saw it.
type End struct {
	Exit       Exit
	StderrTail string // the end of stderr, for errors the CLI reported only there
	TimedOut   bool
	Cancelled  string // the cancel reason; empty when not cancelled
}

// AgentResult is the outcome of a CLI run.
type AgentResult struct {
	Session string // the native session id (to resume)
	Model   string
	Version string // the CLI's version, as it reported it
	Text    string // the final result text
	Usage   Usage
	Exit    Exit
	Failure *AgentFailure // nil on success
	// Tests is the test run after a successful CLI (KIN-35): nil when the attempt had no test command or the CLI
	// failed.
	Tests *TestsRun
}

// TestsRun is how the attempt's test command ended (Code -1: killed, not started or not finished) and the tail of
// its output.
type TestsRun struct {
	Command    string
	Code       int
	TimedOut   bool
	DurationMS int64
	Output     string
}

// Outcome reports success or the failure reason.
func (r AgentResult) Outcome() (bool, string) {
	if r.Failure == nil {
		return true, ""
	}
	return false, r.Failure.Reason()
}

// Transcript folds a run's events into its result.
type Transcript struct {
	session, model, version string
	text                    string
	usage                   Usage
	resulted                bool
	failure                 *AgentFailure
}

// Apply folds one event in. The first cli_limit failure is kept over other failures (it decides BLOCKED).
func (t *Transcript) Apply(e AgentEvent) {
	switch e.Kind {
	case EventSession:
		t.session = first(t.session, e.Session)
		t.model = first(t.model, e.Model)
		t.version = first(t.version, e.Version)
	case EventResult:
		t.resulted = true
		t.text = e.Text
		if e.Usage != nil {
			t.usage = *e.Usage
		}
	case EventUsage:
		if e.Usage != nil && !t.resulted {
			t.usage.Add(*e.Usage)
		}
	case EventFailure:
		if e.Failure != nil && (t.failure == nil || t.failure.Code != FailureCLILimit) {
			f := *e.Failure
			t.failure = &f
		}
	}
	if e.Session != "" && t.session == "" {
		t.session = e.Session
	}
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Result is the run's outcome once the process ended: a cancel decides over a timeout, a timeout over what the
// CLI reported, a reported failure over the exit status.
func (t *Transcript) Result(end End) AgentResult {
	r := AgentResult{Session: t.session, Model: t.model, Version: t.version, Text: t.text, Usage: t.usage, Exit: end.Exit}
	tail := Truncate(strings.TrimSpace(end.StderrTail), MaxErrorMessage)
	switch {
	case end.Cancelled != "":
		r.Failure = &AgentFailure{Code: FailureCancelled, Message: end.Cancelled}
	case end.TimedOut:
		r.Failure = &AgentFailure{Code: FailureTimeout, Message: "timed out"}
	case t.failure != nil:
		f := *t.failure
		r.Failure = &f
	case end.Exit.Code != 0 || end.Exit.Signaled || end.Exit.Lost:
		_, msg := Outcome(end.Exit, "")
		if tail != "" {
			msg += ": " + tail
		}
		code, cause := ClassifyCLIError(tail)
		r.Failure = &AgentFailure{Code: code, Cause: cause, Message: msg}
	case !t.resulted:
		r.Failure = &AgentFailure{Code: FailureCLI, Message: "no result: the CLI ended without reporting one"}
	}
	return r
}

// GitIdentity is a git author/committer (KIN-438). The runner's workspace context validates it; the session only
// carries it.
type GitIdentity struct {
	Name  string
	Email string
}

// IsZero reports no identity.
func (g GitIdentity) IsZero() bool { return g == GitIdentity{} }

// Env is the identity as git's author and committer environment (none for the zero identity).
func (g GitIdentity) Env() []string {
	if g.IsZero() {
		return nil
	}
	return []string{"GIT_AUTHOR_NAME=" + g.Name, "GIT_AUTHOR_EMAIL=" + g.Email, "GIT_COMMITTER_NAME=" + g.Name,
		"GIT_COMMITTER_EMAIL=" + g.Email}
}
