package cliagent

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Claude is the Claude Code dialect (verified against Claude Code 2.1.331 `--help` and recorded output):
//
//	claude -p --output-format stream-json --verbose <permissions> [--model M] [--resume ID]   (prompt on stdin)
//
// Safe mode is `--permission-mode acceptEdits --setting-sources user`: edits in the working directory are allowed,
// read-only git commands are allowed (KIN-476, gitreadonly.go), anything else that would prompt (shell commands,
// network tools) is denied in print mode, and the repository's own
// .claude/settings*.json are not loaded, so untrusted repository settings can neither allow tools nor run hooks on
// the host. The bypass is `--dangerously-skip-permissions`, the Owner's switch (sandbox optional, KIN-513), with the same
// `--setting-sources user` (KIN-423). Every mode adds `--strict-mcp-config`: MCP servers come only from the command
// line, never from the repository's .mcp.json or an agent's frontmatter. The repository's settings reach every mode only
// as effective rules in the --settings JSON (KIN-424, safeSettings). The repository's CLAUDE.md, .claude/rules and
// skills, which `--setting-sources user` leaves out, and the operator's own hooks and MCP servers (an opt-in) come
// back explicitly (KIN-437, extensions.go). The panel's tools of a run are one more server there (KIN-648, tools.go).
// Read-only (a reviewer, KIN-35) is
// `--permission-mode default --disallowedTools Edit,MultiEdit,Write,NotebookEdit,Bash,WebFetch,WebSearch,Task` with the
// safe mode's settings: no writes, no shell, no network tools (a user-level allow of the operator cannot re-enable them
// for a reviewer or a chat turn, KIN-418), no subagents that could be given other tools.
//
// With ShowThinking (KIN-371) the setting showThinkingSummaries asks the API for the summary of the thinking and
// `--include-partial-messages` prints it while it is written. Checked with 2.1.347 against a local fake API: the request
// keeps its model, effort and limits, only thinking.display changes; the API bills the same thinking tokens either way
// and nothing for the summary. Older versions ignore an unknown setting. StreamAnswer (KIN-420) asks only for the partial
// messages: the answer's text_delta pieces; without ShowThinking the thinking stays unsummarised.
type Claude struct{}

// safeSettings is the --settings JSON of every mode: hooks off unless the operator opted in and the floor allows it
// (KIN-437: only the machine's run then — repository settings are not loaded and its skills are copied without
// hooks), the copies of other repositories in ReadDirs cannot be edited (KIN-329; an "Edit" rule covers every tool
// that writes files), and the repository's effective rules apply (KIN-424): its deny lines after the platform's, its
// ask lines, and in safe mode the allow lines the machine already grants (read-only and the bypass take none: a
// reviewer gains nothing from them, the bypass ignores them). Deny rules hold in the bypass too. Safe mode also gets
// the platform's read-only git (KIN-476): its allow lines first and its deny lines before the repository's, so the
// repository can only narrow it.
func safeSettings(r domain.AgentRequest, p domain.Permissions) string {
	type perms struct {
		Allow []string `json:"allow,omitempty"`
		Deny  []string `json:"deny,omitempty"`
		Ask   []string `json:"ask,omitempty"`
	}
	var s struct {
		DisableAllHooks       bool   `json:"disableAllHooks"`
		ShowThinkingSummaries bool   `json:"showThinkingSummaries,omitempty"`
		Permissions           *perms `json:"permissions,omitempty"`
	}
	s.DisableAllHooks, s.ShowThinkingSummaries = !r.Ext.Hooks, r.ShowThinking
	var ps perms
	for _, d := range r.ReadDirs {
		ps.Deny = append(ps.Deny, "Edit(/"+d+"/**)") // "//path": an absolute path
	}
	if p == domain.PermissionsSafe { // read-only git (KIN-476, gitreadonly.go)
		ps.Allow = append(ps.Allow, safeGitAllow...)
		ps.Deny = append(ps.Deny, safeGitDeny...)
	}
	ps.Deny = append(ps.Deny, r.Rules.Claude.Deny...)
	ps.Ask = append(ps.Ask, r.Rules.Claude.Ask...)
	if p == domain.PermissionsSafe {
		ps.Allow = append(ps.Allow, r.Rules.Claude.Allow...)
	}
	if len(ps.Allow)+len(ps.Deny)+len(ps.Ask) > 0 {
		s.Permissions = &ps
	}
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // a rule's "<" or "&" stays one byte in the argument (Adapter.command bounds its size: MaxCLIArg)
	_ = e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// readOnlyDenied are the tools a read-only run (a reviewer, KIN-35; a chat turn, KIN-418) may not use even if a setting
// allowed them.
const readOnlyDenied = "Edit,MultiEdit,Write,NotebookEdit,Bash,WebFetch,WebSearch,Task"

// Name is the agent name.
func (Claude) Name() string { return domain.AgentClaude }

// Args builds the command line. Every value is validated by domain.AgentRequest.Check.
func (Claude) Args(r domain.AgentRequest, p domain.Permissions) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose"}
	if r.ShowThinking || r.StreamAnswer { // KIN-420: a chat turn's answer while it is written, also without the thinking
		args = append(args, "--include-partial-messages")
	}
	switch p {
	case domain.PermissionsBypass:
		// The repository's .claude/settings*.json are untrusted input: they could allow tools, set env, start MCP
		// servers or run hooks. They are not loaded here either (KIN-423); their effective rules come in --settings
		// (KIN-424), so the repository's deny lines hold in the strict sandbox too.
		args = append(args, "--dangerously-skip-permissions", "--setting-sources", "user", "--settings", safeSettings(r, p))
	case domain.PermissionsReadOnly:
		// Default mode in print mode denies whatever would prompt; the write and shell tools are also disallowed.
		denied := readOnlyDenied
		if r.Chat { // KIN-654, chat.go
			denied += "," + chatDeniedMCP
		}
		sources := "user"
		if r.UserSettings != nil { // KIN-655, chatsettings.go: the operator's settings would widen what a chat reads
			sources = ""
		}
		args = append(args, "--permission-mode", "default", "--disallowedTools", denied, "--setting-sources", sources,
			"--settings", withKept(safeSettings(r, p), r.UserSettings))
		if r.Chat {
			args = append(args, "--tools", chatTools, "--disable-slash-commands", "--no-chrome")
		}
	default:
		args = append(args, "--permission-mode", "acceptEdits", "--setting-sources", "user", "--settings", safeSettings(r, p))
	}
	// MCP servers only from the command line (KIN-437): the operator's file when they opted in, never the
	// repository's .mcp.json or an agent's frontmatter.
	args = append(args, "--strict-mcp-config")
	var configs []string
	if r.MCPConfig != "" {
		configs = append(configs, r.MCPConfig)
	}
	if r.Tools != nil { // KIN-648, tools.go
		configs = append(configs, claudePanelConfig(r.Tools))
	}
	if len(configs) > 0 {
		args = append(append(args, "--mcp-config"), configs...)
	}
	if r.Tools != nil {
		args = append(args, "--allowedTools", claudePanelAllowed(r.Tools))
	}
	if r.MemoryDir != "" { // a copy of the repository's CLAUDE.md and .claude/rules (with ClaudeMemoryEnv), nothing else
		args = append(args, "--add-dir", r.MemoryDir)
	}
	if r.SkillsPlugin != "" { // the repository's skills and agents, sanitised
		args = append(args, "--plugin-dir", r.SkillsPlugin)
	}
	for _, d := range r.AddDirs { // the attachments (KIN-124): the attempt's own copies, outside the worktree
		args = append(args, "--add-dir", d)
	}
	for _, d := range r.ReadDirs { // the directory above the copies, so that no repository is an added directory itself
		args = append(args, "--add-dir", d)
	}
	if r.Outputs != "" && p != domain.PermissionsReadOnly { // the outbox (KIN-132): written, outside the worktree
		args = append(args, "--add-dir", r.Outputs)
	}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	if r.Resume != "" {
		args = append(args, "--resume", r.Resume)
	}
	return args
}

// Env is the dialect's own environment: no self-update while a run uses the binary.
func (Claude) Env() []string { return []string{"DISABLE_AUTOUPDATER=1"} }

// Parser returns a parser for one run's stream.
func (Claude) Parser() Parser { return &claudeParser{} }

// claudeParser keeps the usage last seen of each API message (KIN-418): Claude prints one assistant line per content
// block, each with its message's usage so far, so a message's usage is reported once, as what grew since its last line.
// The budget is therefore checked per line: a run can pass it by at most one API message's tokens (and what it spends
// in the grace period after SIGTERM) before it is stopped.
type claudeParser struct {
	seen  map[string]domain.Usage
	order []string // message ids, oldest first
}

// maxSeenMessages bounds claudeParser.seen; past it the oldest message is forgotten (its lines are long printed: Claude
// prints a message's blocks together, interleaved only with the few subagents running at the same time).
const maxSeenMessages = 4096

type claudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Model     string `json:"model"`
	Version   string `json:"claude_code_version"`
	// assistant
	Message *struct {
		ID      string        `json:"id"`
		Usage   *claudeTokens `json:"usage"`
		Content claudeContent `json:"content"`
	} `json:"message"`
	Error json.RawMessage `json:"error"` // assistant: "rate_limit", "authentication_failed", …; api_retry: a string too
	// rate_limit_event
	RateLimit *struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
		Type     string `json:"rateLimitType"`
	} `json:"rate_limit_info"`
	// result
	IsError    bool          `json:"is_error"`
	Result     string        `json:"result"`
	NumTurns   int           `json:"num_turns"`
	DurationMS int64         `json:"duration_ms"`
	CostUSD    float64       `json:"total_cost_usd"`
	Usage      *claudeTokens `json:"usage"`
}

// claudeContent is a message's content blocks; a user message may have a plain string instead (left empty here).
type claudeContent []claudeBlock

func (c *claudeContent) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		*c = nil
		return nil
	}
	return json.Unmarshal(b, (*[]claudeBlock)(c))
}

type claudeBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// tool_result (KIN-497): the call it answers, its content (a string or text blocks), whether it failed
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// resultText is a tool_result block's output: its string, or its text blocks one per line (images and others left out).
func (b claudeBlock) resultText() string {
	var s string
	if json.Unmarshal(b.Content, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(b.Content, &parts)
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

type claudeTokens struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
}

// claudeErrors maps the assistant message's error code to a typed failure.
var claudeErrors = map[string]string{
	"rate_limit":            domain.CauseRateLimit,
	"authentication_failed": domain.CauseAuth,
	"billing_error":         domain.CauseBilling,
}

func (p *claudeParser) Parse(line []byte) []domain.AgentEvent {
	var l claudeLine
	if json.Unmarshal(line, &l) != nil {
		return nil // not an event (the raw output is streamed anyway)
	}
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "init":
			return []domain.AgentEvent{{Kind: domain.EventSession, Session: l.SessionID, Model: l.Model, Version: l.Version}}
		case "api_retry":
			return []domain.AgentEvent{{Kind: domain.EventRetrying, Session: l.SessionID,
				Text: domain.Truncate(strings.Trim(string(l.Error), `"`), domain.MaxErrorMessage)}}
		}
	case "assistant":
		evs := claudeAssistant(l)
		if u := p.usage(l); u != nil {
			evs = append(evs, domain.AgentEvent{Kind: domain.EventUsage, Session: l.SessionID, Usage: u})
		}
		return evs
	case "user":
		return claudeToolResults(l)
	case "rate_limit_event":
		if l.RateLimit != nil && l.RateLimit.Status == "rejected" {
			f := &domain.AgentFailure{Code: domain.FailureCLILimit, Cause: domain.CauseRateLimit,
				Message: "rate limit reached: " + l.RateLimit.Type}
			if l.RateLimit.ResetsAt > 0 {
				f.ResetsAt = time.Unix(l.RateLimit.ResetsAt, 0).UTC()
			}
			return []domain.AgentEvent{{Kind: domain.EventFailure, Session: l.SessionID, Failure: f}}
		}
	case "result":
		return claudeResult(l)
	}
	return nil
}

// usage is what the line's API message spent since its previous line (nil: nothing new).
func (p *claudeParser) usage(l claudeLine) *domain.Usage {
	if l.Message == nil || l.Message.Usage == nil || l.Message.ID == "" {
		return nil
	}
	m := l.Message.Usage
	now := domain.Usage{InputTokens: m.Input, OutputTokens: m.Output, CacheReadTokens: m.CacheRead, CacheWriteTokens: m.CacheWrite}
	if p.seen == nil {
		p.seen = map[string]domain.Usage{}
	}
	was, known := p.seen[l.Message.ID]
	if !known {
		if len(p.order) >= maxSeenMessages {
			delete(p.seen, p.order[0])
			p.order = p.order[1:]
		}
		p.order = append(p.order, l.Message.ID)
	}
	p.seen[l.Message.ID] = now
	d := domain.Usage{InputTokens: max(0, now.InputTokens-was.InputTokens), OutputTokens: max(0, now.OutputTokens-was.OutputTokens),
		CacheReadTokens: max(0, now.CacheReadTokens-was.CacheReadTokens), CacheWriteTokens: max(0, now.CacheWriteTokens-was.CacheWriteTokens)}
	if d == (domain.Usage{}) {
		return nil
	}
	return &d
}

func claudeAssistant(l claudeLine) []domain.AgentEvent {
	if l.Message == nil {
		return nil
	}
	var code string
	_ = json.Unmarshal(l.Error, &code)
	if code != "" { // a synthetic message carrying an API error: its text is the error
		var text []string
		for _, c := range l.Message.Content {
			if c.Type == "text" {
				text = append(text, c.Text)
			}
		}
		msg := domain.Truncate(strings.Join(text, " "), domain.MaxErrorMessage)
		f := &domain.AgentFailure{Code: domain.FailureCLI, Message: msg}
		if cause, ok := claudeErrors[code]; ok {
			f.Code, f.Cause = domain.FailureCLILimit, cause
		} else if f.Code, f.Cause = domain.ClassifyCLIError(msg); f.Code == domain.FailureCLI {
			f.Message = domain.Truncate(code+": "+msg, domain.MaxErrorMessage)
		}
		return []domain.AgentEvent{{Kind: domain.EventFailure, Session: l.SessionID, Failure: f}}
	}
	var evs []domain.AgentEvent
	for _, c := range l.Message.Content {
		switch c.Type {
		case "text":
			evs = append(evs, domain.AgentEvent{Kind: domain.EventText, Session: l.SessionID,
				Text: domain.Truncate(c.Text, domain.MaxEventText)})
		case "tool_use":
			evs = append(evs, domain.AgentEvent{Kind: domain.EventToolUse, Session: l.SessionID, ToolID: domain.Truncate(c.ID, 128),
				Tool: domain.Truncate(c.Name, 128), Input: domain.Truncate(string(c.Input), domain.MaxToolInput)})
		}
	}
	return evs
}

// claudeToolResults are the results a user message hands back to the model (KIN-497): one event per tool_result block.
func claudeToolResults(l claudeLine) []domain.AgentEvent {
	if l.Message == nil {
		return nil
	}
	var evs []domain.AgentEvent
	for _, c := range l.Message.Content {
		if c.Type == "tool_result" && c.ToolUseID != "" {
			evs = append(evs, domain.AgentEvent{Kind: domain.EventToolResult, Session: l.SessionID,
				ToolID: domain.Truncate(c.ToolUseID, 128), Text: domain.Truncate(c.resultText(), domain.MaxEventText), Failed: c.IsError})
		}
	}
	return evs
}

func claudeResult(l claudeLine) []domain.AgentEvent {
	u := domain.Usage{CostUSD: l.CostUSD, Turns: l.NumTurns, DurationMS: l.DurationMS}
	if l.Usage != nil {
		u.InputTokens, u.OutputTokens = l.Usage.Input, l.Usage.Output
		u.CacheReadTokens, u.CacheWriteTokens = l.Usage.CacheRead, l.Usage.CacheWrite
	}
	res := domain.AgentEvent{Kind: domain.EventResult, Session: l.SessionID, Text: domain.Truncate(l.Result, domain.MaxEventText),
		Usage: &u}
	if !l.IsError && !strings.HasPrefix(l.Subtype, "error") {
		return []domain.AgentEvent{res}
	}
	msg := l.Result
	if msg == "" {
		msg = l.Subtype
	}
	msg = domain.Truncate(msg, domain.MaxErrorMessage)
	code, cause := domain.ClassifyCLIError(msg)
	return []domain.AgentEvent{
		{Kind: domain.EventFailure, Session: l.SessionID, Failure: &domain.AgentFailure{Code: code, Cause: cause, Message: msg}},
		res,
	}
}
