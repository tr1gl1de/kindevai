package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Command/event channel (KIN-22, KB KIN-A-18). After runner.authorized both directions carry sequenced streams
// with application ACKs (at-least-once transfer, idempotent processing):
//
//   - Commands, Control Plane → runner: taken from the durable outbox into a per-runner log that assigns a
//     monotonic Seq; re-sent until the runner acknowledges them (after a reconnect and on an ACK timeout).
//   - Events, runner → Control Plane: written to the runner's bounded on-disk spool first (fsync), sent in spool
//     order and deleted only once the Control Plane acknowledged them after its commit.
//
// Both streams use the same receive rule (Cursor): a stream is identified by an epoch (a random id of the sender's
// log; a new one restarts numbering), the receiver applies only the next Seq, ignores duplicates and drops a gap
// (the sender re-sends from the last ACK: go-back-N). ACKs are cumulative. Base is the sender's last acknowledged
// Seq: a receiver whose state is behind it (restored from a backup, data dir wiped) jumps forward instead of
// waiting forever for messages that no longer exist.
const (
	TypeCommand           = "runner.command"            // server → runner: Command
	TypeCommandAck        = "runner.command.ack"        // runner → server: Ack (cumulative)
	TypeEvent             = "runner.event"              // runner → server: Event
	TypeEventAck          = "runner.event.ack"          // server → runner: Ack (cumulative)
	TypeReconcile         = "runner.reconcile"          // server → runner: Reconcile, sent when a session opens
	TypeReconcileResponse = "runner.reconcile.response" // runner → server: ReconcileResponse
)

// Command kinds. Commands are typed, policy-checked step assignments resolved by runner adapters, never shell
// strings. A runner acknowledges a kind it does not implement (and logs it), so new kinds can be added (KIN-43
// plan.discuss, KIN-51 approvals) without stalling the stream on older runners.
const (
	CommandAssign = "execution.assign" // body: Assign (KIN-23)
	CommandCancel = "execution.cancel" // body: Cancel
)

// Event kinds. Every event belongs to one attempt (Step + Fence); AttemptSeq numbers the attempt's events from 1.
const (
	EventAccepted      = "execution.accepted"       // the runner took the assignment
	EventStarted       = "execution.started"        // the process was launched
	EventOutput        = "execution.output"         // body: Output
	EventOutputDropped = "execution.output.dropped" // body: OutputDropped — the spool was full
	EventCompleted     = "execution.completed"      // terminal: success
	EventFailed        = "execution.failed"         // terminal, body: Failure
	// Workspace events (KIN-29), sent before the attempt's process starts and before its terminal event.
	EventWorkspacePrepared = "workspace.prepared" // body: WorkspacePrepared
	EventWorkspaceChanges  = "workspace.changes"  // body: WorkspaceChanges
	// EventWorkspacePreparing reports that the runner is preparing the attempt's workspace (KIN-71), when it starts
	// and periodically while it lasts; the Control Plane extends the claim's lease with it.
	EventWorkspacePreparing = "workspace.preparing" // body: WorkspacePreparing
	// EventAgent is one typed event of the attempt's AI CLI (KIN-79): its session, text, tool use, result or
	// failure, parsed from the CLI's output (the raw output goes as execution.output).
	EventAgent = "execution.agent" // body: AgentEvent
	// EventTests is the runner's test evidence (KIN-35): the assignment's TestCommand run in the worktree after the
	// AI CLI ended, sent before the attempt's final workspace.changes and terminal event.
	EventTests = "execution.tests" // body: TestResult
	// EventWorkspacePushed reports that a publish attempt (KIN-36) pushed the step's work branch, before its
	// terminal event.
	EventWorkspacePushed = "workspace.pushed" // body: WorkspacePushed
)

// TerminalEvent reports whether kind ends an attempt.
func TerminalEvent(kind string) bool { return kind == EventCompleted || kind == EventFailed }

var eventKinds = map[string]bool{EventAccepted: true, EventStarted: true, EventOutput: true, EventOutputDropped: true,
	EventCompleted: true, EventFailed: true, EventWorkspacePrepared: true, EventWorkspaceChanges: true, EventAgent: true,
	EventWorkspacePreparing: true, EventTests: true, EventWorkspacePushed: true}

// Limits of the channel. MaxOutputChunk raw bytes of output escape to at most 6× in JSON (\u00XX), so an output
// event stays below MaxMessageBytes.
const (
	MaxIDLen       = 128
	MaxBodyBytes   = 56 << 10
	MaxOutputChunk = 8 << 10
	MaxReasonLen   = 1024
)

// Command is the payload of runner.command. ID is the command id (unique per runner; the runner's handlers are
// idempotent by it), Seq its position in the runner's command log.
type Command struct {
	Epoch string          `json:"epoch"`
	Seq   int64           `json:"seq"`
	Base  int64           `json:"base"` // the last Seq the runner acknowledged, as the Control Plane knows it
	ID    string          `json:"id"`
	Kind  string          `json:"kind"`
	Body  json.RawMessage `json:"body,omitempty"`
}

// Ack is the payload of runner.command.ack and runner.event.ack: every message of the epoch up to Seq is done.
type Ack struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

// Event is the payload of runner.event. Seq/Base are the spool's (transport), AttemptSeq the attempt's (domain;
// the Control Plane stores each (Step, Fence, AttemptSeq) once). Fence is the attempt's fencing token: an event
// whose token is no longer current is rejected, so a stale runner never overwrites state.
type Event struct {
	Epoch      string          `json:"epoch"`
	Seq        int64           `json:"seq"`
	Base       int64           `json:"base"`
	Step       string          `json:"step"`
	Fence      int64           `json:"fence"`
	AttemptSeq int64           `json:"attemptSeq"`
	Kind       string          `json:"kind"`
	At         int64           `json:"at"` // unix milliseconds on the runner
	Body       json.RawMessage `json:"body,omitempty"`
}

// Assign is the body of execution.assign (KIN-23): the attempt to run as typed fields, never a shell string. The
// runner checks it again before launching (project allowlist, known adapter, repository and scope format), so a
// compromised or buggy Control Plane cannot make it run another project's work.
type Assign struct {
	Step       string   `json:"step"`
	Fence      int64    `json:"fence"`
	Execution  string   `json:"execution"`
	Task       string   `json:"task"`
	Project    string   `json:"project"`
	Repository string   `json:"repository"` // "owner/name"
	Scope      []string `json:"scope"`      // repository-relative paths the step may change
	// Adapter is the agent to run: AdapterMock, or the AI CLI routing chose (KIN-33: "claude", "codex"; run by the
	// CLI adapters, KIN-79).
	Adapter  string `json:"adapter"`
	Scenario string `json:"scenario,omitempty"`
	// Model is the CLI's model routing chose from the role binding ("" = the CLI's default); Role the step's
	// platform role (planner, implementer, reviewer), informational (KIN-33).
	Model string `json:"model,omitempty"`
	Role  string `json:"role,omitempty"`
	// The CLI run (KIN-79; adapters claude and codex only). Prompt is the prompt/context package: the runner writes it
	// to a file in the attempt's state directory, outside the worktree, and the CLI reads it on stdin. Resume is the
	// native session id to continue (empty: a new session). BypassPermissions asks for the CLI's permission bypass,
	// which the runner grants to an implementer (KIN-513: with or without the optional strict egress sandbox).
	// TimeoutSec bounds the run (0: the runner's default).
	Prompt            string `json:"prompt,omitempty"`
	Resume            string `json:"resume,omitempty"`
	BypassPermissions bool   `json:"bypassPermissions,omitempty"`
	TimeoutSec        int64  `json:"timeoutSec,omitempty"`
	// MaxTokens is the run's token budget (KIN-418, chat.go): the runner stops the CLI once it spent more and fails the
	// attempt with FailureBudget. 0: none. Only for a runner that advertised CapabilityChat.
	MaxTokens int64 `json:"maxTokens,omitempty"`
	// The review loop (KIN-35). TestCommand is the repository's test command: after the CLI ended successfully the
	// runner runs it with /bin/sh in the worktree, inside the attempt's confinement, and reports execution.tests.
	// DiffBase..DiffHead is the work a reviewer (Role reviewer) reviews: the runner adds the bounded diff to its
	// prompt and runs the CLI read-only.
	TestCommand string `json:"testCommand,omitempty"`
	DiffBase    string `json:"diffBase,omitempty"`
	DiffHead    string `json:"diffHead,omitempty"`
	// BranchHead is the published head of the step's work branch (a CI fix round's implementer, KIN-106): the runner
	// continues the worktree from it, fetching the branch from the repository when its cache does not hold it.
	BranchHead string `json:"branchHead,omitempty"`
	// Base is the branch the attempt's worktree starts from (the repository's integration branch, KIN-26/KIN-29).
	// Empty: the attempt runs in an empty directory (no registered repository).
	Base string `json:"base,omitempty"`
	// Credential is added by the Control Plane right before sending (Channel.Prepare), never stored in its command
	// log: a short-lived installation token for Repository only (KIN-28).
	Credential *GitCredential `json:"credential,omitempty"`
	// Attachments are the files of the plan chat message a turn answers (KIN-124): the runner downloads each from
	// AttachmentPath with its Token (added by Channel.Prepare like Credential, never stored) into the attempt's
	// state directory, outside the worktree, before the CLI starts. Untrusted data: they change nothing else.
	Attachments []AttachmentRef `json:"attachments,omitempty"`
	// OutputsToken authorizes uploading the attempt's agent artifacts (KIN-131) to OutputsPath: added by
	// Channel.Prepare for CLI attempts like Credential, never stored; bound to the runner and the attempt (step, fence)
	// and accepted only while the attempt is current.
	OutputsToken string `json:"outputsToken,omitempty"`
	// ForbiddenFiles are the task's plan chat attachments a publish attempt (KIN-229) must not push: the runner
	// refuses when a file the work changed has one's size and SHA-256. Additive: a runner that predates it ignores it.
	ForbiddenFiles []FileDigest `json:"forbiddenFiles,omitempty"`
	// Reads are the project's other repositories the agent may read (KIN-329), only for a runner that advertised
	// CapabilityReads and a project whose Owner allowed it. At most MaxReads.
	Reads []RepositoryRead `json:"reads,omitempty"`
	// Tools connects the CLI to the panel's MCP server for this run (KIN-648, tools.go). Only for a runner that
	// advertised CapabilityTools.
	Tools *PanelTools `json:"tools,omitempty"`
	// Capabilities are the tools the step needs (the plan's step capabilities, KIN-405) and SDKInstall the project's
	// policy for installing a missing one (sdk.go: SDKInstallOn, SDKInstallOff; absent: allowed). Names and on/off
	// only: the runner installs nothing but the SDKs of its own closed list (NeededSDKs) from its own pinned sources.
	// Only a runner that advertised CapabilitySDKInstall acts on them.
	Capabilities []string `json:"capabilities,omitempty"`
	SDKInstall   string   `json:"sdkInstall,omitempty"`
	// Merge asks a conflict resolution's implementer (KIN-389, merge.go) to merge the head of Base into the step's work
	// branch (continued from BranchHead) before the CLI starts. Only for a runner that advertised CapabilityMerge.
	Merge bool `json:"merge,omitempty"`
	// CommitMessage is the neutral message (the step's title) of the commit of work the agent leaves uncommitted
	// (KIN-438); the agent writes its own commits. Untrusted: the runner keeps one bounded line of it.
	CommitMessage string `json:"commitMessage,omitempty"`
	// BotIdentity is the GitHub App's bot as a commit identity (KIN-438), added right before sending: the runner's
	// commit identity when its operator set none and has no git identity of their own.
	BotIdentity *GitIdentity `json:"botIdentity,omitempty"`
	// Deprecated (KIN-509): the runner ignores it, a repository's settings apply as they are. Kept for one release so a
	// runner and a control plane of different versions still talk; the control plane stopped sending it with KIN-510. Was: the Owner's approvals of
	// widening lines of the repository's agent settings file (KIN-425),
	// added right before sending: the runner applies one only to the file it read from Base's head when the path and
	// the SHA-256 are exactly these, and only for allow lines that file has. Never trusted from the repository; an
	// runner since KIN-509 ignores them. At most MaxSettingsApprovals.
	SettingsApprovals []SettingsApproval `json:"settingsApprovals,omitempty"`
}

// SettingsApproval is one approval of an Assign: a repository-relative settings file, the hex SHA-256 of the content
// it was approved for and the allow lines approved (at most MaxApprovedLines).
type SettingsApproval struct {
	Path   string   `json:"path"`
	SHA256 string   `json:"sha256"`
	Allow  []string `json:"allow"`
}

// Bounds of Assign.SettingsApprovals.
const (
	MaxSettingsApprovals = 4
	MaxApprovedLines     = 32
)

// GitIdentity is a git author/committer.
type GitIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// FileDigest is a file by size and hex SHA-256 (KIN-229).
type FileDigest struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// MaxForbiddenFiles bounds Assign.ForbiddenFiles: a publish assignment with that many stays below MaxBodyBytes.
const MaxForbiddenFiles = 500

// AttachmentRef is one file an attempt's CLI gets (KIN-124).
type AttachmentRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"` // the display name (untrusted; the runner makes its own file name of it)
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"` // hex: the runner verifies the download
	Kind   string `json:"kind"`   // image | video | text | document | archive
	Token  string `json:"token,omitempty"`
}

// Attachment delivery (KIN-124). AttachmentPath + id is the download endpoint: outside /api/ (runners are machines),
// authorized only by the token in "Authorization: Bearer", which binds the runner, the attempt (step, fence) and the
// attachment and expires; the Control Plane also requires the attempt to be current.
const (
	AttachmentPath = "/runner/attachments/"
	MaxAttachments = 10
	// MaxAttachmentBytes and MaxAttachmentsBytes bound what a runner downloads for one attempt (the Control Plane's
	// own limits are lower).
	MaxAttachmentBytes  = 64 << 20
	MaxAttachmentsBytes = 128 << 20
	MaxAttachmentToken  = 1024
)

// Agent artifact upload (KIN-131, KB KIN-A-29). The runner POSTs each file of an attempt's outbox to OutputsPath
// with "Authorization: Bearer <Assign.OutputsToken>", the raw bytes as the body (Content-Length = the file's size)
// and its manifest in headers: OutputNameHeader (the display name, URL query-escaped UTF-8) and OutputSHA256Header
// (lowercase hex). 201 answers with OutputStored; a refusal is OutputRefused with a status: 401 invalid_token,
// 409 stale_fence (nothing stored), 413 file_too_large | attempt_too_large, 422 too_many_files | empty_file |
// checksum_mismatch | invalid_manifest, 429 upload_busy (retry later), 507 quota_exceeded.
// The cheap checks (token, manifest, per-file size) answer before the body is read: a runner whose body write
// fails reads the response before treating the upload as a network failure.
const (
	OutputsPath        = "/runner/outputs"
	OutputNameHeader   = "X-Kindev-Output-Name"
	OutputSHA256Header = "X-Kindev-Output-Sha256"
)

// OutputStored is the stored artifact: Name is unique in the attempt (the Control Plane may suffix it).
type OutputStored struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

// OutputRefused is a refused upload: Error the code, Limit the limit reached when there is one.
type OutputRefused struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
}

// Agent adapters a runner may be assigned: the mock agent and the AI CLIs (KIN-32/KIN-79).
const (
	AdapterMock   = "mock"
	AdapterClaude = "claude"
	AdapterCodex  = "codex"
	// AdapterPublish pushes the step's reviewed work branch (KIN-36; Role RolePublisher, DiffHead the commit): no
	// process runs. The runner reports workspace.pushed before execution.completed.
	AdapterPublish = "publish"
	RolePublisher  = "publisher"
)

// CLIAdapter reports an adapter that runs an AI CLI.
func CLIAdapter(adapter string) bool { return adapter == AdapterClaude || adapter == AdapterCodex }

// MaxPromptBytes bounds Assign.Prompt (the command body must stay below MaxBodyBytes).
const MaxPromptBytes = 32 << 10

// Failure.Reason of an assignment the runner would not start: RefusedPrefix and why. ReasonInvalidPrompt is the refusal
// of the prompt itself, which sending it again cannot mend (KIN-712); other refusals may pass on a new try.
const (
	RefusedPrefix       = "assignment refused by the runner: "
	ReasonInvalidPrompt = RefusedPrefix + "invalid assignment: prompt"
)

// Mock scenarios (AdapterMock): deterministic behaviours of the mock agent process.
const (
	ScenarioSuccess = "success" // prints a few lines, exits 0
	ScenarioFail    = "fail"    // exits 1 on every attempt
	ScenarioFlaky   = "flaky"   // fails on the first attempt (fence 1), succeeds on a retry
	ScenarioCrash   = "crash"   // kills itself with SIGKILL (no result)
	ScenarioHang    = "hang"    // runs until it is cancelled
	ScenarioGate    = "gate"    // waits until the file "release" appears in its working directory, then exits 0
	// ScenarioScope changes files in its worktree (KIN-51): the first attempt writes demo/scope.txt and outside.txt
	// (beyond the mock plan's scope "demo") and waits like gate; a later attempt writes demo/scope.txt and exits 0.
	ScenarioScope = "scope"
)

// MockScenarios lists every scenario.
var MockScenarios = []string{ScenarioSuccess, ScenarioFail, ScenarioFlaky, ScenarioCrash, ScenarioHang, ScenarioGate,
	ScenarioScope}

// Cancel is the body of execution.cancel: the runner stops the attempt's whole process group. Reason
// "stale_fence": the Control Plane rejected the attempt's events because a newer token exists; "cancelled": the
// task or execution was cancelled.
type Cancel struct {
	Step   string `json:"step"`
	Fence  int64  `json:"fence"`
	Reason string `json:"reason"`
}

// CancelStaleFence is Cancel.Reason for an attempt whose token was superseded.
const CancelStaleFence = "stale_fence"

// CancelCancelled is Cancel.Reason for an attempt of a cancelled task or execution.
const CancelCancelled = "cancelled"

// CancelInterrupted is Cancel.Reason for an attempt the Owner interrupted (KIN-532): the runner stops the AI CLI at a
// safe point (once the tool call in flight has its result), keeps the worktree's work on the step's branch and reports
// the attempt cancelled with the reason "interrupted" and the CLI's session, which the next attempt resumes.
const CancelInterrupted = "interrupted"

// CancelRunnerDisabled is Cancel.Reason for the attempts of a runner the Owner disabled (KIN-63). CancelRunnerRevoked
// is never sent (a revoked runner never connects again): it is the reason a revoked runner stops its attempts with
// itself, on close code 4410.
const (
	CancelRunnerDisabled = "runner_disabled"
	CancelRunnerRevoked  = "runner_revoked"
)

// CancelScopeExceeded is Cancel.Reason for an attempt that changed files beyond its approved scope (KIN-51): the
// step waits for a new approval.
const CancelScopeExceeded = "scope_exceeded"

// AssignCommandID and CancelCommandID are the deterministic command ids of an attempt's assignment and
// cancellation: a repeated use case appends nothing, and the stale-fence cancel and a task cancel share one.
func AssignCommandID(step string, fence int64) string {
	return fmt.Sprintf("assign/%s/%d", step, fence)
}

// CancelCommandID: see AssignCommandID.
func CancelCommandID(step string, fence int64) string {
	return fmt.Sprintf("cancel/%s/%d", step, fence)
}

// Output is the body of execution.output: a chunk of a process stream at byte Offset of that stream. Offsets count
// the redacted stream the runner sends (KIN-77) and are informational: the Control Plane may mask the data again, so
// a stored chunk's length need not match the next chunk's offset.
type Output struct {
	Stream string `json:"stream"` // stdout | stderr
	Offset int64  `json:"offset"`
	Data   string `json:"data"`
}

// OutputDropped is the body of execution.output.dropped: output lost because the spool was full (overflow policy:
// output is dropped and counted, lifecycle events are kept).
type OutputDropped struct {
	Bytes  int64 `json:"bytes"`
	Chunks int64 `json:"chunks"`
}

// Started is the body of execution.started (KIN-25): the agent (CLI adapter, e.g. "mock") that runs the attempt.
// The Control Plane counts the attempt's agent time from this event's time to its terminal event's time.
type Started struct {
	Agent string `json:"agent,omitempty"`
	// SDKs are the SDKs of the runner's data directory the attempt runs with (sdk.go): installed for it or reused. At
	// most MaxSDKReports, one per SDK. Absent: none, or a runner that predates it.
	SDKs []SDKInstalled `json:"sdks,omitempty"`
}

// Failure is the body of execution.failed. Code classifies a failure the Control Plane treats specially; for an AI
// CLI run (KIN-79) Cause refines it (FailureCLILimit: rate_limit | auth | billing), ResetsAt is when a rate limit
// resets (unix milliseconds, if the CLI said so) and Agent is what the run reported before it failed.
type Failure struct {
	Reason   string       `json:"reason"`
	Code     string       `json:"code,omitempty"`
	Cause    string       `json:"cause,omitempty"`
	ResetsAt int64        `json:"resetsAt,omitempty"`
	Agent    *AgentReport `json:"agent,omitempty"`
	// SDK is the failed SDK install (sdk.go), with Code FailureSDKInstall only.
	SDK *SDKFailure `json:"sdk,omitempty"`
}

// Failure codes of an AI CLI run (KIN-79). FailureCLILimit: the CLI hit its subscription/rate limit or is logged
// out; the step waits (BLOCKED cli_limit) instead of using its retry budget. The others are informational.
const (
	FailureCLILimit  = "cli_limit"
	FailureCLIError  = "cli_error"
	FailureTimeout   = "timeout"
	FailureCancelled = "cancelled"
)

// TestResult is the body of execution.tests: how the test command ended (ExitCode -1 when it was killed or did not
// start), how long it ran and the masked tail of its output (at most MaxTestOutput bytes).
type TestResult struct {
	Command    string `json:"command"`
	ExitCode   int    `json:"exitCode"`
	TimedOut   bool   `json:"timedOut,omitempty"`
	DurationMS int64  `json:"durationMs"`
	Output     string `json:"output,omitempty"`
}

// MaxTestOutput bounds TestResult.Output; MaxTestCommand bounds Assign.TestCommand.
const (
	MaxTestOutput  = 4 << 10
	MaxTestCommand = 500
)

// Completed is the body of execution.completed: what the AI CLI run reported (nil for the mock agent).
type Completed struct {
	Agent *AgentReport `json:"agent,omitempty"`
}

// AgentReport is an AI CLI run's report (KIN-79): its native session id (to resume), model, CLI version and usage.
// Result is the run's final answer (KIN-34: the planner's plan), masked and at most MaxAgentResult bytes, cut
// further so the event body stays within MaxBodyBytes; it is untrusted text.
type AgentReport struct {
	Session string      `json:"session,omitempty"`
	Model   string      `json:"model,omitempty"`
	Version string      `json:"version,omitempty"`
	Usage   *AgentUsage `json:"usage,omitempty"`
	Result  string      `json:"result,omitempty"`
	// Outputs is what became of the files the agent left in its outbox (KIN-132); nil when the attempt had none.
	Outputs *OutputsReport `json:"outputs,omitempty"`
	// ResumeMissed: the session to resume (Assign.Resume) was not found on the runner, so a chat turn (KIN-418) was
	// answered in a fresh session from its prompt alone.
	ResumeMissed bool `json:"resumeMissed,omitempty"`
	// Rules are the files the CLI loaded as rules (KIN-437): the repository's and the runner machine's memory, rules,
	// skills, settings and MCP configuration, by path and SHA-256, never their content; at most MaxRuleFiles, RulesMore
	// counts the rest.
	Rules     []RuleFile `json:"rules,omitempty"`
	RulesMore int        `json:"rulesMore,omitempty"`
	// Settings is what the runner made of the agent settings (KIN-425): the repository's settings files and lines, the
	// allow lines dropped and those applied by an approval, and the machine's permission lines. Bounded by the runner
	// (MaxSettingsLines per list, MaxSettingsLine per line) and checked again by the Control Plane.
	// Deprecated (KIN-509): no longer sent by the runner; the control plane (since KIN-510) ignores it.
	Settings *AgentSettings `json:"settings,omitempty"`
	// TrackerActions is the agent's tracker actions file as the runner read it (KIN-477/KIN-478): JSON
	// {"version":1,"actions":[{"kind":"close|stage|comment","issue":"KIN-7","stage":"…","commit":"<sha>","text":"…"}]},
	// at most MaxTrackerActionsBytes. Untrusted: the Control Plane checks every action against the attempt's own project
	// and repository before anything reaches the tracker.
	TrackerActions json.RawMessage `json:"trackerActions,omitempty"`
	// Decision is the agent's request for the owner's decision as the runner read it (KIN-480): JSON
	// {"version":1,"kind":"choice|confirm","question":"…","options":[{"id":"a","label":"…","detail":"…"}],
	// "recommended":"a"}, at most MaxDecisionBytes, sent only with a completed run. Untrusted: the Control Plane checks
	// it, pauses the step it knows (never one the file names) and accepts only an answer that is one of the options.
	Decision json.RawMessage `json:"decision,omitempty"`
}

// MaxTrackerActionsBytes bounds AgentReport.TrackerActions; a bigger file is not sent.
const MaxTrackerActionsBytes = 16 << 10

// MaxDecisionBytes bounds AgentReport.Decision; a bigger request is not sent.
const MaxDecisionBytes = 8 << 10

// AgentSettings is the settings part of an AgentReport.
type AgentSettings struct {
	RepoFiles []SettingsFile `json:"repoFiles,omitempty"`
	Repo      SettingsLayer  `json:"repo"`
	Machine   SettingsLayer  `json:"machine"`
	Dropped   []string       `json:"dropped,omitempty"`
	Approved  []string       `json:"approved,omitempty"`
	More      int            `json:"more,omitempty"`
	// Mode is the CLI's permission mode (safe, read-only, bypass): approved lines apply only in safe mode (Claude), so
	// elsewhere the runner reports them in Dropped.
	Mode string `json:"mode,omitempty"`
}

// SettingsFile is a settings file by repository-relative path and hex SHA-256.
type SettingsFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// SettingsLayer is one layer of agent settings: Claude's permission lines, Codex's sandbox mode and network access.
type SettingsLayer struct {
	Allow        []string `json:"allow,omitempty"`
	Deny         []string `json:"deny,omitempty"`
	Ask          []string `json:"ask,omitempty"`
	CodexSandbox string   `json:"codexSandbox,omitempty"`
	CodexNetwork *bool    `json:"codexNetwork,omitempty"`
}

// Bounds of AgentReport.Settings.
const (
	MaxSettingsLines = 32
	MaxSettingsLine  = 256
)

// RuleFile is one rule file of an AgentReport. Source is "repository" or "machine"; Kind is memory | rule | skill |
// settings | mcp; Path is repository-relative or under "~/" (or "$CODEX_HOME/") on the runner, at most
// MaxRuleFilePath bytes; SHA256 is hex ("" when the file was too large to hash).
type RuleFile struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	// Status is "" for a file that applied, else why it did not: not_regular (a symlink is never read), too_large,
	// over_limit.
	Status string `json:"status,omitempty"`
}

// Bounds of AgentReport.Rules.
const (
	MaxRuleFiles    = 64
	MaxRuleFilePath = 160
)

// OutputsReport is the attempt's agent artifacts (KIN-132, KB KIN-A-29): the files uploaded (their manifest), the
// entries skipped with the reason (at most MaxOutputSkips, MoreSkipped counts the rest), and Lost, why the files
// were not returned at all ("" when they were handled).
type OutputsReport struct {
	Returned    []ReturnedOutput `json:"returned,omitempty"`
	Skipped     []SkippedOutput  `json:"skipped,omitempty"`
	MoreSkipped int              `json:"moreSkipped,omitempty"`
	Lost        string           `json:"lost,omitempty"`
}

// ReturnedOutput is one uploaded artifact: ID and Name as the Control Plane stored it.
type ReturnedOutput struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SkippedOutput is an outbox entry that was not returned and why (a runner reason or a Control Plane code).
type SkippedOutput struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// MaxOutputSkips bounds OutputsReport.Skipped.
const MaxOutputSkips = 50

// MaxAgentResult bounds AgentReport.Result (bytes).
const MaxAgentResult = 24 << 10

// AgentUsage is the token usage and cost of a run as the CLI reported it (Codex reports no cost).
type AgentUsage struct {
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	CostUSD          float64 `json:"costUsd"`
	Turns            int     `json:"turns"`
	DurationMS       int64   `json:"durationMs"`
}

// Bounds of an AgentEvent's text fields: an event is a summary (the raw output is streamed separately) and its
// body stays below MaxBodyBytes even when every byte escapes to \u00XX.
const (
	MaxAgentText  = 6 << 10
	MaxAgentInput = 1 << 10
)

// AgentEvent is the body of execution.agent: one typed event of the AI CLI (kind session | text | tool_use |
// tool_result | usage | result | failure | retrying). KIN-497: a tool_use and the tool_result that answers it share ID;
// a result's output is Text and Failed says the tool reported an error.
type AgentEvent struct {
	Kind     string      `json:"kind"`
	Session  string      `json:"session,omitempty"`
	Model    string      `json:"model,omitempty"`
	Version  string      `json:"version,omitempty"`
	Text     string      `json:"text,omitempty"`
	Tool     string      `json:"tool,omitempty"`
	Input    string      `json:"input,omitempty"`
	ID       string      `json:"id,omitempty"`
	Failed   bool        `json:"failed,omitempty"`
	Usage    *AgentUsage `json:"usage,omitempty"`
	Code     string      `json:"code,omitempty"` // failure: its code, cause and reset time
	Cause    string      `json:"cause,omitempty"`
	Message  string      `json:"message,omitempty"`
	ResetsAt int64       `json:"resetsAt,omitempty"`
}

// FailureNetwork: the attempt did not run because its strict egress sandbox could not be built or verified
// (KIN-31, fail-closed). The step waits for the network (WAITING, reason network) instead of using its retry
// budget.
const FailureNetwork = "network"

// Reconcile is the payload of runner.reconcile: the Control Plane asks for the runner's process and spool state
// whenever a session opens (a lost heartbeat means "unknown", never "stopped": reconcile before any retry).
type Reconcile struct {
	RequestID string `json:"requestId"`
}

// ReconcileResponse is the payload of runner.reconcile.response.
type ReconcileResponse struct {
	RequestID string `json:"requestId"`
	// Attempts are the attempts the runner knows: running processes and finished ones whose terminal event is
	// still in the spool (Result set).
	Attempts []AttemptStatus `json:"attempts"`
	Spool    SpoolOffsets    `json:"spool"`
	Commands Ack             `json:"commands"` // the last command the runner applied
}

// AttemptStatus is one attempt in a reconcile response.
type AttemptStatus struct {
	Step    string `json:"step"`
	Fence   int64  `json:"fence"`
	PID     int    `json:"pid,omitempty"`
	PGID    int    `json:"pgid,omitempty"`
	Running bool   `json:"running"`
	// Result is the terminal event kind still waiting in the spool (execution.completed|failed), at spool ResultSeq.
	Result    string `json:"result,omitempty"`
	ResultSeq int64  `json:"resultSeq,omitempty"`
}

// SpoolOffsets describe the runner's event spool.
type SpoolOffsets struct {
	Epoch        string `json:"epoch"`
	Acked        int64  `json:"acked"`        // the last Seq the Control Plane acknowledged
	Last         int64  `json:"last"`         // the last Seq written
	Bytes        int64  `json:"bytes"`        // on disk
	LimitBytes   int64  `json:"limitBytes"`   // configured limit
	DroppedBytes int64  `json:"droppedBytes"` // output dropped since the runner started
}

// Verdict is what a receiver does with a sequenced message.
type Verdict int

const (
	Invalid   Verdict = iota // malformed sequence fields: a protocol error
	Apply                    // the next message: apply it, then store the returned cursor and ACK
	Duplicate                // already applied: ACK again, do nothing else
	Gap                      // a message before it is missing: drop it, the sender re-sends from the last ACK
)

func (v Verdict) String() string {
	return [...]string{"invalid", "apply", "duplicate", "gap"}[v]
}

// Cursor is a receiver's position in one stream: the epoch and the last Seq applied.
type Cursor struct {
	Epoch string
	Last  int64
}

// Receive decides what to do with message seq of epoch whose sender last saw base acknowledged, and returns the
// cursor to store (for Apply: once the message is applied; for Duplicate and Gap it may have moved to a new
// epoch or forward to base).
func (c Cursor) Receive(epoch string, seq, base int64) (Verdict, Cursor) {
	if epoch == "" || seq < 1 || base < 0 || base >= seq {
		return Invalid, c
	}
	if epoch != c.Epoch {
		c = Cursor{Epoch: epoch}
	}
	if base > c.Last {
		c.Last = base
	}
	switch {
	case seq <= c.Last:
		return Duplicate, c
	case seq == c.Last+1:
		return Apply, Cursor{Epoch: epoch, Last: seq}
	}
	return Gap, c
}

var kindRE = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// ErrChannelField: a channel message failed validation (the connection is closed with CloseProtocolError).
var ErrChannelField = errors.New("invalid channel message")

func checkID(name, v string) error {
	if v == "" || len(v) > MaxIDLen || strings.IndexFunc(v, func(r rune) bool { return unicode.IsControl(r) || r == ' ' }) >= 0 {
		return fmt.Errorf("%w: %s", ErrChannelField, name)
	}
	return nil
}

// Validate checks the command's fields and size.
func (c Command) Validate() error {
	if err := checkID("epoch", c.Epoch); err != nil {
		return err
	}
	if err := checkID("id", c.ID); err != nil {
		return err
	}
	if !kindRE.MatchString(c.Kind) || len(c.Kind) > MaxIDLen {
		return fmt.Errorf("%w: kind", ErrChannelField)
	}
	if c.Seq < 1 || c.Base < 0 || c.Base >= c.Seq {
		return fmt.Errorf("%w: seq", ErrChannelField)
	}
	if len(c.Body) > MaxBodyBytes {
		return fmt.Errorf("%w: body too large", ErrChannelField)
	}
	return nil
}

// Validate checks the event's fields and size.
func (e Event) Validate() error {
	if err := checkID("epoch", e.Epoch); err != nil {
		return err
	}
	if err := checkID("step", e.Step); err != nil {
		return err
	}
	if !eventKinds[e.Kind] {
		return fmt.Errorf("%w: kind", ErrChannelField)
	}
	if e.Seq < 1 || e.Base < 0 || e.Base >= e.Seq || e.Fence < 1 || e.AttemptSeq < 1 {
		return fmt.Errorf("%w: seq", ErrChannelField)
	}
	if len(e.Body) > MaxBodyBytes {
		return fmt.Errorf("%w: body too large", ErrChannelField)
	}
	return nil
}
