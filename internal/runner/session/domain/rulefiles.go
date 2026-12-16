package domain

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The repository's and the machine's rules as the CLI loads them (KIN-437). Rules as text — CLAUDE.md / AGENTS.md,
// .claude/rules, skills — apply from both sources; permissions are the floor ∩ machine ∩ repository narrowing
// (KIN-424). The operator's own hooks and MCP servers run only when the runner's operator opts in
// (AgentExtensions) and the floor allows it; the repository's never do. Which files applied is reported with the
// attempt (RuleFiles): names and hashes, never the content.

// AgentExtensions are the runner operator's opt-ins to their own hooks and MCP servers (runner flags --agent-hooks,
// --agent-mcp; off by default). The repository's hooks and MCP servers never run, whatever is set here.
type AgentExtensions struct {
	Hooks bool
	MCP   bool
}

// For is what the platform floor lets run in permission mode p: nothing in read-only (a reviewer or a chat turn only
// reads: an MCP tool could write or reach the network, a hook could run anything), the opt-ins otherwise.
func (e AgentExtensions) For(p Permissions) AgentExtensions {
	if p == PermissionsReadOnly {
		return AgentExtensions{}
	}
	return e
}

// Kinds of a rule file.
const (
	RuleMemory   = "memory"   // CLAUDE.md, AGENTS.md
	RuleRule     = "rule"     // .claude/rules/*.md
	RuleSkill    = "skill"    // a skill's SKILL.md
	RuleAgent    = "agent"    // a subagent, .claude/agents/*.md (KIN-449)
	RuleSettings = "settings" // .claude/settings.json, config.toml (permissions)
	RuleMCP      = "mcp"      // the operator's MCP server configuration
)

// Bounds of the rule files reported.
const (
	MaxRuleFiles    = 64
	MaxRuleFilePath = 160
)

// RuleFile is a file the CLI loaded as rules: who owns it, what it is, its path (repository-relative, or under "~/"
// or "$CODEX_HOME/" on the machine) and the SHA-256 of its content ("" when it could not be read whole).
type RuleFile struct {
	Source SettingsSource `json:"source"`
	Kind   string         `json:"kind"`
	Path   string         `json:"path"`
	SHA256 string         `json:"sha256,omitempty"`
	// Status is "" for a file that applied, else why it did not (RuleNotRegular, RuleTooLarge, RuleOverLimit), or
	// RuleTruncated for one that applied cut.
	Status string `json:"status,omitempty"`
}

// Why a repository's rule file was not applied (KIN-437 review).
const (
	RuleNotRegular = "not_regular" // a symlink, directory or device: never read
	RuleTooLarge   = "too_large"   // over the size bound of one file
	RuleOverLimit  = "over_limit"  // past the bound of files or bytes of all of them
	// RuleTruncated: applied, but cut (an agent's description over MaxAgentDescription, KIN-449 review).
	RuleTruncated = "truncated"
)

// RuleFiles are the rule files of a run, at most MaxRuleFiles; More counts the ones left out.
type RuleFiles struct {
	Files []RuleFile `json:"files,omitempty"`
	More  int        `json:"more,omitempty"`
}

// Add records f, its path made printable and bounded; a file already listed is not added again.
func (r *RuleFiles) Add(f RuleFile) {
	f.Path = cutPrintable(f.Path, MaxRuleFilePath)
	if !sha256Re.MatchString(f.SHA256) {
		f.SHA256 = ""
	}
	for _, g := range r.Files {
		if g.Source == f.Source && g.Path == f.Path {
			return
		}
	}
	if len(r.Files) >= MaxRuleFiles {
		r.More++
		return
	}
	r.Files = append(r.Files, f)
}

// Empty reports whether no file is listed.
func (r RuleFiles) Empty() bool { return len(r.Files) == 0 && r.More == 0 }

// cutPrintable keeps printable ASCII and other non-control runes of s, at most n bytes.
func cutPrintable(s string, n int) string {
	var b strings.Builder
	for _, c := range s {
		if c < 0x20 || c == 0x7f || c >= 0x80 && c < 0xa0 {
			c = '?'
		}
		if b.Len()+len(string(c)) > n {
			break
		}
		b.WriteRune(c)
	}
	return b.String()
}

// skillKeys are the frontmatter keys a repository skill keeps (KIN-437): what describes it and when it is used.
// Everything else is dropped, above all hooks (commands on the host), allowed-tools (permissions while the skill
// runs), model, context and agent: a repository may only narrow, and its skill's text is guidance, not policy.
var skillKeys = map[string]bool{
	"name": true, "description": true, "when_to_use": true, "argument-hint": true, "disable-model-invocation": true,
	"user-invocable": true,
}

var frontmatterKeyRe = regexp.MustCompile(`^([A-Za-z0-9_-]+)[ \t]*:`)

// SanitiseSkill returns a repository skill's SKILL.md with only the frontmatter keys in skillKeys (and their indented
// continuation lines); the body is kept. A frontmatter that is not closed is dropped whole. name is the skill's
// directory name, set when the frontmatter has none. Imports and dynamic context are neutralised (NoShellInjection,
// NeutraliseImports).
func SanitiseSkill(name string, data []byte) []byte {
	out := sanitiseFrontmatter(name, data, func(key, _ string) (bool, bool) { return skillKeys[key], true }, nil, nil)
	return NeutraliseImports(NoShellInjection(out))
}

// agentKeys are the frontmatter keys a repository agent (.claude/agents/*.md) keeps (KIN-449), each with the check of
// its value: what names and describes it, which model it uses and its colour. Everything else is dropped — tools,
// disallowedTools, permissionMode, mcpServers, hooks, skills, memory, isolation, background, initialPrompt, effort, …:
// a subagent inherits the session's effective rules (floor ∩ machine ∩ repository narrowing) and never widens them.
var agentKeys = map[string]*regexp.Regexp{
	"name":        AgentNameRe,
	"description": nil, // free text, also on continuation lines; capped at MaxAgentDescription
	"model":       regexp.MustCompile(`^(sonnet|opus|haiku|inherit)$`),
	"color":       regexp.MustCompile(`^[a-z]{1,16}$`),
}

// AgentNameRe is what a repository agent's name (its file name without .md, or the name in its frontmatter) may be.
var AgentNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// MaxAgentDescription bounds a repository agent's description (bytes): Claude lists every agent's description in the
// request, so a longer one is cut (and the attempt reports it, RuleTruncated).
const MaxAgentDescription = 1024

// SanitiseAgent is SanitiseAgentReport without the report.
func SanitiseAgent(name string, data []byte, pinnedModel bool) []byte {
	out, _ := SanitiseAgentReport(name, data, pinnedModel)
	return out
}

// SanitiseAgentReport returns a repository agent's file with only the frontmatter keys in agentKeys whose value is a
// plain one (name, model and color on one line, unquoted or quoted; model one of the aliases), the description cut at
// MaxAgentDescription (cut says so); with pinnedModel (the session runs a model the platform chose) the agent's model is
// always "inherit". The body is kept, but it cannot import files (@path) or run commands (!`command`). name is the
// agent's file name, set when the frontmatter has no valid name.
func SanitiseAgentReport(name string, data []byte, pinnedModel bool) (out []byte, cut bool) {
	var extra []string
	if pinnedModel {
		extra = []string{"model: inherit"}
	}
	out = sanitiseFrontmatter(name, data, func(key, value string) (bool, bool) {
		re, ok := agentKeys[key]
		if !ok || re == nil {
			return ok, ok
		}
		if key == "model" && pinnedModel {
			return false, false
		}
		v := strings.TrimSpace(value)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		return re.MatchString(v), false // a plain value: no continuation line (which could turn it into a mapping)
	}, func(key string, lines []string) []string {
		if key != "description" {
			return lines
		}
		var short []string
		short, cut = capDescription(lines)
		return short
	}, extra)
	return NeutraliseImports(NoShellInjection(out)), cut
}

var blockIndicatorRe = regexp.MustCompile(`^[|>][-+]?[0-9]?$`)

// capDescription returns the description key's lines unchanged when they fit MaxAgentDescription; otherwise its text
// (the value and the continuation lines, trimmed) cut at a rune boundary as a literal block scalar, and true.
func capDescription(lines []string) ([]string, bool) {
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	if n <= MaxAgentDescription {
		return lines, false
	}
	var text []string
	for i, l := range lines {
		l = strings.TrimSpace(l)
		if i == 0 {
			l = strings.TrimSpace(frontmatterKeyRe.ReplaceAllString(l, ""))
			if blockIndicatorRe.MatchString(l) || l == "" {
				continue
			}
		}
		text = append(text, l)
	}
	t := strings.Join(text, "\n")
	if len(t) > MaxAgentDescription {
		t = t[:MaxAgentDescription]
		for !utf8.ValidString(t) {
			t = t[:len(t)-1]
		}
	}
	out := []string{"description: |-"}
	for _, l := range strings.Split(t, "\n") {
		out = append(out, "  "+l)
	}
	return out, true
}

// sanitiseFrontmatter keeps the frontmatter keys keep accepts (given the key and the rest of its line), with their
// indented continuation lines when keep says so too; rewrite (nil: none) may change a kept key's lines; extra lines
// are added at the end. The body is kept. A frontmatter that is not closed is dropped whole (its text becomes body).
// name is set when no name key is kept.
func sanitiseFrontmatter(name string, data []byte, keep func(key, value string) (keepKey, keepContinuation bool),
	rewrite func(key string, lines []string) []string, extra []string) []byte {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")) // a BOM
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	if strings.TrimRight(string(first), " \t\r") != "---" {
		return append([]byte("---\nname: "+name+"\n---\n"), data...)
	}
	type group struct {
		key   string
		lines []string
	}
	var kept []group
	hasName := false
	closed, continuing, consumed := false, false, 0
	for consumed < len(rest) {
		line, _, _ := bytes.Cut(rest[consumed:], []byte("\n"))
		consumed += len(line) + 1
		t := strings.TrimRight(string(line), "\r")
		if strings.TrimRight(t, " \t") == "---" {
			closed = true
			break
		}
		switch m := frontmatterKeyRe.FindStringSubmatch(t); {
		case m != nil:
			keeping, cont := keep(m[1], t[len(m[0]):])
			continuing = keeping && cont
			hasName = hasName || keeping && m[1] == "name"
			if keeping {
				kept = append(kept, group{key: m[1], lines: []string{t}})
			}
		case t == "" || t[0] == ' ' || t[0] == '\t':
			if continuing { // a continuation of the key before (or a blank line): kept with it
				kept[len(kept)-1].lines = append(kept[len(kept)-1].lines, t)
			}
		default:
			continuing = false // a top-level line that is not a plain key (anchors, complex keys, …)
		}
	}
	var out bytes.Buffer
	out.WriteString("---\n")
	if !hasName || !closed {
		out.WriteString("name: " + name + "\n")
	}
	if closed {
		for _, g := range kept {
			if rewrite != nil {
				g.lines = rewrite(g.key, g.lines)
			}
			for _, l := range g.lines {
				out.WriteString(l + "\n")
			}
		}
	}
	for _, l := range extra {
		out.WriteString(l + "\n")
	}
	out.WriteString("---\n")
	if closed {
		if consumed < len(rest) {
			out.Write(rest[consumed:])
		}
	} else {
		out.Write(rest) // no frontmatter after all: the text is body (with its keys as plain text)
	}
	return out.Bytes()
}

// shellFenceRe is the opener of a dynamic-context block (```! … ```, also with more backticks or tildes), wherever it
// stands.
var shellFenceRe = regexp.MustCompile("(`{3,}|~{3,})!")

// maxNeutralise bounds the passes of NoShellInjection and NeutraliseImports; each pass removes or splits at least one
// occurrence, so real text reaches its fixed point long before.
const maxNeutralise = 64

// NoShellInjection turns Claude's dynamic context into plain text: "!`command`" (with any number of "!" before the
// backtick) and a "```!" block run the command when a skill loads. Every "!" right before a backtick goes, and every
// "!" right after a fence of three or more backticks or tildes, until nothing is left (KIN-449 review).
func NoShellInjection(data []byte) []byte {
	for range maxNeutralise {
		next := bytes.ReplaceAll(data, []byte("!`"), []byte("`"))
		next = shellFenceRe.ReplaceAll(next, []byte("$1"))
		if bytes.Equal(next, data) {
			break
		}
		data = next
	}
	for bytes.Contains(data, []byte("!`")) || shellFenceRe.Match(data) { // past the bound: no "!" next to a backtick
		data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte("!`"), []byte("`")), []byte("`!"), []byte("`"))
		data = shellFenceRe.ReplaceAll(data, []byte("$1"))
	}
	return data
}

var (
	// importPathRe: an @ followed by a path (~, /, .) imports it whatever comes before.
	importPathRe = regexp.MustCompile(`@([~/.])`)
	// importWordRe: an @ at the start of a word — after the start, any Unicode space or other non-identifier
	// character — imports a relative path.
	importWordRe = regexp.MustCompile(`(^|[^\p{L}\p{N}_])@([\p{L}\p{N}_-])`)
)

// NeutraliseImports keeps a repository memory file (CLAUDE.md, a rule), skill or agent from importing other files:
// "@path" would make the CLI read that file — anywhere it can, ~/.aws/credentials included — into the agent's context.
// Such an @ gets a space after it: every @ before ~, / or ., and every @ that starts a word (after the start of the
// text, any Unicode space or any non-identifier character; KIN-449 review: Go's \s is ASCII only). A mail address
// (me@example.com) stays.
func NeutraliseImports(data []byte) []byte {
	data = importPathRe.ReplaceAll(data, []byte("@ ${1}"))
	for range maxNeutralise {
		next := importWordRe.ReplaceAll(data, []byte("${1}@ ${2}"))
		if bytes.Equal(next, data) {
			break
		}
		data = next
	}
	return data
}
