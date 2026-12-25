package cliagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Codex is the Codex CLI dialect:
//
//	codex exec --json --skip-git-repo-check <permissions> [--model M] [resume ID] -   (prompt on stdin: "-")
//
// Codex is not installed on the development runner, so the flags and the JSONL event format (thread.started,
// item.started/completed with agent_message, command_execution, file_change, mcp_tool_call, web_search,
// turn.completed with usage, turn.failed, error) follow the Codex CLI documentation of `codex exec`; the recorded
// streams in testdata are hand-written to it. Safe mode is `--sandbox workspace-write` (Codex's own sandbox: writes
// only in the workspace, no network; exec never asks for approval, so read-only git already runs there and needs no
// allow-list like Claude's, KIN-476). The bypass is
// `--dangerously-bypass-approvals-and-sandbox` (the Owner's switch, sandbox optional). `--full-auto` is not used. Read-only (a reviewer, KIN-35) is `--sandbox read-only`.
// The repository's effective rules (KIN-424) narrow safe mode only: its sandbox_mode read-only and network_access false
// become flags that override the CLI's own config files; the bypass, which turns Codex's sandbox off, ignores them (Adapter logs a warning).
type Codex struct{}

// Name is the agent name.
func (Codex) Name() string { return domain.AgentCodex }

// Args builds the command line. Every value is validated by domain.AgentRequest.Check.
func (Codex) Args(r domain.AgentRequest, p domain.Permissions) []string {
	args := []string{"exec", "--json", "--skip-git-repo-check"}
	switch p {
	case domain.PermissionsBypass:
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	case domain.PermissionsReadOnly:
		args = append(args, "--sandbox", "read-only")
	default: // safe
		if r.Rules.Codex.SandboxMode == domain.CodexReadOnly { // the repository narrows to read-only (KIN-424)
			args = append(args, "--sandbox", "read-only")
		} else {
			args = append(args, "--sandbox", "workspace-write")
		}
		if n := r.Rules.Codex.NetworkAccess; n != nil && !*n { // only ever off: it overrides the machine's config.toml
			args = append(args, "-c", "sandbox_workspace_write.network_access=false")
		}
		if r.Outputs != "" && r.Rules.Codex.SandboxMode != domain.CodexReadOnly {
			// The outbox (KIN-132) is a writable root of Codex's own sandbox: a TOML array of one basic string.
			args = append(args, "-c", "sandbox_workspace_write.writable_roots=["+tomlString(r.Outputs)+"]")
		}
	}
	// The repository is never a trusted Codex project (KIN-426): its .codex/config.toml (MCP servers on the host) and
	// .codex/rules (commands out of the sandbox) stay unloaded. The attempt's own CODEX_HOME trusts nothing (codexhome.go);
	// this override is the second layer, for a run without one.
	args = append(args, "-c", untrustedProjects(r.Workdir, r.WorkdirResolved))
	// The operator's hooks and MCP servers (KIN-437): off unless they opted in and the floor allows, in every mode.
	if !r.Ext.Hooks {
		args = append(args, "-c", "features.hooks=false")
	}
	for _, s := range r.CodexMCPServers { // a bare TOML key (cliagent checks the name)
		args = append(args, "-c", "mcp_servers."+s+".enabled=false")
	}
	if r.Chat { // KIN-654, chat.go
		args = append(args, codexChatArgs(r.CodexFeatures)...)
	}
	if r.Tools != nil { // KIN-648, tools.go
		args = append(args, codexPanelArgs(r.Tools)...)
	}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	if r.Resume != "" {
		args = append(args, "resume", r.Resume)
	} else if len(r.Images) > 0 {
		// The attachments' images (KIN-124), one comma-separated value (no path has a comma: AgentRequest.Check), so
		// the option cannot swallow the "-" that follows. A resumed session gets their paths in the prompt only.
		args = append(args, "--image="+strings.Join(r.Images, ","))
	}
	return append(args, "-")
}

// untrustedProjects is the `projects` override that marks each directory an untrusted Codex project (a TOML inline
// table; it replaces the operator's table for this run only).
func untrustedProjects(dirs ...string) string {
	var b strings.Builder
	b.WriteString("projects={")
	n := 0
	for i, d := range dirs {
		if d == "" || slices.Contains(dirs[:i], d) {
			continue
		}
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		b.WriteString(tomlString(d) + `={trust_level="untrusted"}`)
	}
	b.WriteByte('}')
	return b.String()
}

// tomlString quotes s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, c)
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Env is the dialect's own environment (none: CODEX_HOME, when not ~/.codex, comes from the runner's config).
func (Codex) Env() []string { return nil }

// Parser returns a parser for one run's stream.
func (Codex) Parser() Parser { return &codexParser{} }

type codexParser struct {
	session string
	last    string // the last agent message: the run's result text
	usage   domain.Usage
}

type codexLine struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item *struct {
		ID      string          `json:"id"`
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Command string          `json:"command"`
		Changes json.RawMessage `json:"changes"`
		Server  string          `json:"server"`
		Tool    string          `json:"tool"`
		Query   string          `json:"query"`
		// KIN-497: how the item ended
		Output   string `json:"aggregated_output"`
		ExitCode *int   `json:"exit_code"`
		Status   string `json:"status"`
	} `json:"item"`
	Usage *struct {
		Input  int64 `json:"input_tokens"`
		Cached int64 `json:"cached_input_tokens"`
		Output int64 `json:"output_tokens"`
	} `json:"usage"`
}

func (p *codexParser) Parse(line []byte) []domain.AgentEvent {
	var l codexLine
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	ev := func(e domain.AgentEvent) []domain.AgentEvent {
		e.Session = p.session
		return []domain.AgentEvent{e}
	}
	switch l.Type {
	case "thread.started":
		p.session = l.ThreadID
		return ev(domain.AgentEvent{Kind: domain.EventSession})
	case "item.started":
		if l.Item != nil && l.Item.Type == "command_execution" {
			e := tool("command", l.Item.Command)
			e.ToolID = domain.Truncate(l.Item.ID, 128)
			return ev(e)
		}
	case "item.completed":
		return p.item(l)
	case "turn.completed":
		u := domain.Usage{Turns: 1}
		if l.Usage != nil {
			u.InputTokens, u.CacheReadTokens, u.OutputTokens = l.Usage.Input, l.Usage.Cached, l.Usage.Output
		}
		p.usage.Add(u)
		total := p.usage
		return ev(domain.AgentEvent{Kind: domain.EventResult, Text: domain.Truncate(p.last, domain.MaxEventText), Usage: &total})
	case "turn.failed":
		msg := l.Message
		if l.Error != nil {
			msg = l.Error.Message
		}
		return ev(failure(msg))
	case "error":
		// Codex also reports transient trouble (reconnecting) as error; only a limit or logout fails the run here,
		// anything else fails it with turn.failed.
		if code, _ := domain.ClassifyCLIError(l.Message); code == domain.FailureCLILimit {
			return ev(failure(l.Message))
		}
		return ev(domain.AgentEvent{Kind: domain.EventRetrying, Text: domain.Truncate(l.Message, domain.MaxErrorMessage)})
	}
	return nil
}

func (p *codexParser) item(l codexLine) []domain.AgentEvent {
	if l.Item == nil {
		return nil
	}
	it := l.Item
	id := domain.Truncate(it.ID, 128)
	// KIN-497: the end of a tool item is its result; failed when Codex says so or the command exited non-zero.
	result := domain.AgentEvent{Kind: domain.EventToolResult, Session: p.session, ToolID: id,
		Failed: it.Status == "failed" || it.ExitCode != nil && *it.ExitCode != 0}
	var e domain.AgentEvent
	switch it.Type {
	case "agent_message":
		p.last = it.Text
		e = domain.AgentEvent{Kind: domain.EventText, Session: p.session, Text: domain.Truncate(it.Text, domain.MaxEventText)}
		return []domain.AgentEvent{e}
	case "command_execution": // reported as a call when it started
		result.Text = domain.Truncate(it.Output, domain.MaxEventText) // cut to MaxToolOutput once masked (the executor)
		return []domain.AgentEvent{result}
	case "file_change":
		e = tool("file_change", string(it.Changes))
	case "mcp_tool_call":
		e = tool("mcp:"+it.Server+"/"+it.Tool, "")
	case "web_search":
		e = tool("web_search", it.Query)
	default: // reasoning, todo_list, …
		return nil
	}
	e.Session, e.ToolID = p.session, id
	return []domain.AgentEvent{e, result}
}

func tool(name, input string) domain.AgentEvent {
	return domain.AgentEvent{Kind: domain.EventToolUse, Tool: domain.Truncate(name, 128), Input: domain.Truncate(input, domain.MaxToolInput)}
}

func failure(msg string) domain.AgentEvent {
	msg = domain.Truncate(strings.TrimSpace(msg), domain.MaxErrorMessage)
	code, cause := domain.ClassifyCLIError(msg)
	return domain.AgentEvent{Kind: domain.EventFailure, Failure: &domain.AgentFailure{Code: code, Cause: cause, Message: msg}}
}
