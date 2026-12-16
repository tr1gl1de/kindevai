package domain

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Agent settings from two sources (KIN-423, epic KIN-416); the platform floor applies them in KIN-424:
//
//   - the repository's committed settings, read from the base branch's head and never from the agent's working copy:
//     untrusted input that may only narrow ("narrow only": its allow lines are widening and are kept here only for
//     KIN-424 to intersect with the floor; deny and ask narrow). Only Claude's permissions allow/deny/ask and Codex's
//     sandbox_mode and sandbox_workspace_write.network_access are kept; everything else (hooks, env, MCP servers,
//     apiKeyHelper, defaultMode and bypass switches, additional directories, profiles, providers, …) is dropped with a
//     warning. settings.local.json and anything outside the repository are never read as the repository's.
//   - the runner machine's own settings (~/.claude, ~/.codex): the runner's operator owns them, so they are trusted
//     like the platform policy. They are reported (the same permission fields, plus which instruction files and skills
//     exist), not filtered; the CLI loads them itself.
//
// Effective rules = platform floor ∩ machine settings ∩ repository narrowing. A file that is too large, not a regular
// file or malformed is ignored with a warning: it never fails the attempt and never widens anything.

// The files read as the repository's settings (repository-relative).
const (
	RepoClaudeSettings = ".claude/settings.json"
	RepoCodexConfig    = ".codex/config.toml"
)

// The files read as the runner machine's settings (relative to the user's home; Codex's to CODEX_HOME).
const (
	MachineClaudeSettings = ".claude/settings.json"
	MachineClaudeMemory   = ".claude/CLAUDE.md"
	MachineClaudeSkills   = ".claude/skills"
	MachineCodexConfig    = "config.toml"
	MachineCodexAgents    = "AGENTS.md"
)

// Bounds of a settings file and of what is kept of it.
const (
	MaxSettingsFile     = 64 << 10
	MaxSettingsRules    = 256 // per list (allow, deny, ask)
	MaxSettingsRuleLen  = 512
	MaxSettingsWarnings = 32
	MaxMachineSkills    = 128
	maxWarningDetail    = 80
	maxTOMLDepth        = 32
)

// SettingsSource says who owns a settings file.
type SettingsSource string

const (
	SourceRepository SettingsSource = "repository" // untrusted, narrow only
	SourceMachine    SettingsSource = "machine"    // the runner operator's, trusted
)

// Warning codes of a settings file.
const (
	WarnTooLarge    = "too_large"    // over MaxSettingsFile: ignored
	WarnNotRegular  = "not_regular"  // a symlink, directory or submodule: ignored
	WarnUnreadable  = "unreadable"   // the reader failed: ignored
	WarnMalformed   = "malformed"    // not valid JSON/TOML (or not UTF-8): ignored
	WarnIgnoredKey  = "ignored_key"  // a repository key the platform never takes (hooks, env, MCP, …)
	WarnInvalidRule = "invalid_rule" // a permission rule that is not Tool or Tool(specifier): dropped
	WarnTooMany     = "too_many"     // more than MaxSettingsRules rules in a list: the rest dropped
	WarnBadValue    = "bad_value"    // a known key with a value outside its domain: dropped
	WarnNotRead     = "not_read"     // a file that is never read as the repository's (settings.local.json, …)
)

// SettingsWarning is one thing a settings file had that was not taken. Detail is printable ASCII, bounded.
type SettingsWarning struct {
	File   string `json:"file"`
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// ClaudeRules are Claude Code permission rules ("Tool" or "Tool(specifier)"), deduplicated, in file order.
type ClaudeRules struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
	Ask   []string `json:"ask,omitempty"`
}

// Empty reports whether no rule is set.
func (c ClaudeRules) Empty() bool { return len(c.Allow)+len(c.Deny)+len(c.Ask) == 0 }

// Codex sandbox modes (config.toml sandbox_mode).
const (
	CodexReadOnly         = "read-only"
	CodexWorkspaceWrite   = "workspace-write"
	CodexDangerFullAccess = "danger-full-access"
)

// CodexRules are the Codex settings taken: sandbox_mode and sandbox_workspace_write.network_access (nil: unset).
type CodexRules struct {
	SandboxMode   string `json:"sandboxMode,omitempty"`
	NetworkAccess *bool  `json:"networkAccess,omitempty"`
}

// Empty reports whether nothing is set.
func (c CodexRules) Empty() bool { return c.SandboxMode == "" && c.NetworkAccess == nil }

// SettingsFile is a settings file as a reader found it. Present false: there is none. Problem: a reader-side warning
// code (WarnTooLarge, WarnNotRegular, WarnUnreadable) when the content could not be taken; Data is then ignored.
type SettingsFile struct {
	Path    string
	Present bool
	Data    []byte
	Problem string
	SHA256  string // of Data, hex; empty when not read
}

// RepoRules is the sanitised result of a repository's settings files. Sanitised is not safe to apply as is: only
// Claude.Deny, Claude.Ask, Codex.SandboxMode read-only and Codex.NetworkAccess false narrow. Claude.Allow (and a wider
// sandbox mode or network access true) WIDEN: KIN-424 must intersect them with the platform floor and the machine's
// settings, keeping an allow line only when those already allow it, or drop it unless the owner approved the file's
// hash (KIN-425).
type RepoRules struct {
	Claude   ClaudeRules       `json:"claude"`
	Codex    CodexRules        `json:"codex"`
	Files    []SettingsDigest  `json:"files,omitempty"` // the files read and their hashes (approval of widening, KIN-425)
	Warnings []SettingsWarning `json:"warnings,omitempty"`
}

// SettingsDigest names a settings file that was read and the SHA-256 of its content.
type SettingsDigest struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// SanitiseRepoSettings parses the repository's settings files (RepoClaudeSettings, RepoCodexConfig) as untrusted
// input. A file at any other path is not read (WarnNotRead).
func SanitiseRepoSettings(files []SettingsFile) RepoRules {
	var out RepoRules
	w := &warnings{}
	for _, f := range files {
		if !f.Present {
			continue
		}
		if f.Path != RepoClaudeSettings && f.Path != RepoCodexConfig {
			w.add(f.Path, WarnNotRead, "")
			continue
		}
		if !w.usable(f) {
			continue
		}
		if f.SHA256 != "" {
			out.Files = append(out.Files, SettingsDigest{Path: f.Path, SHA256: f.SHA256})
		}
		if f.Path == RepoClaudeSettings {
			out.Claude = parseClaudeSettings(f.Path, f.Data, SourceRepository, w)
		} else {
			out.Codex, _, _ = parseCodexConfig(f.Path, f.Data, SourceRepository, w)
		}
	}
	out.Warnings = w.list
	return out
}

// MachineFiles is what a reader found of the runner machine's settings.
type MachineFiles struct {
	ClaudeSettings SettingsFile
	CodexConfig    SettingsFile
	ClaudeMemory   bool     // ~/.claude/CLAUDE.md exists
	CodexAgents    bool     // CODEX_HOME/AGENTS.md exists
	Skills         []string // the directory names under ~/.claude/skills
}

// MachineRules is the runner machine's settings as reported: trusted, so nothing is filtered out, only parsed.
type MachineRules struct {
	Claude       ClaudeRules `json:"claude"`
	Codex        CodexRules  `json:"codex"`
	ClaudeMemory bool        `json:"claudeMemory,omitempty"`
	CodexAgents  bool        `json:"codexAgents,omitempty"`
	Skills       []string    `json:"skills,omitempty"`
	// CodexMCPServers are the names of the MCP servers the machine's config.toml declares (KIN-437: switched off
	// unless the operator opted in); CodexConfigUnread: a config.toml is there but could not be parsed, so its servers
	// are unknown.
	CodexMCPServers   []string          `json:"codexMcpServers,omitempty"`
	CodexConfigUnread bool              `json:"codexConfigUnread,omitempty"`
	Files             []SettingsDigest  `json:"files,omitempty"`
	Warnings          []SettingsWarning `json:"warnings,omitempty"`
}

var skillNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ReadMachineSettings parses the runner machine's settings. Keys other than the permission fields are the CLI's own
// business and are not warned about; malformed or oversized files still are.
func ReadMachineSettings(m MachineFiles) MachineRules {
	out := MachineRules{ClaudeMemory: m.ClaudeMemory, CodexAgents: m.CodexAgents}
	w := &warnings{}
	if f := m.ClaudeSettings; f.Present && w.usable(f) {
		out.Claude = parseClaudeSettings(f.Path, f.Data, SourceMachine, w)
		if f.SHA256 != "" {
			out.Files = append(out.Files, SettingsDigest{Path: f.Path, SHA256: f.SHA256})
		}
	}
	if f := m.CodexConfig; f.Present {
		out.CodexConfigUnread = true // until it is parsed
	}
	if f := m.CodexConfig; f.Present && w.usable(f) {
		var parsed bool
		out.Codex, out.CodexMCPServers, parsed = parseCodexConfig(f.Path, f.Data, SourceMachine, w)
		out.CodexConfigUnread = !parsed
		if f.SHA256 != "" {
			out.Files = append(out.Files, SettingsDigest{Path: f.Path, SHA256: f.SHA256})
		}
	}
	for _, s := range m.Skills {
		if skillNameRe.MatchString(s) && !slices.Contains(out.Skills, s) && len(out.Skills) < MaxMachineSkills {
			out.Skills = append(out.Skills, s)
		}
	}
	slices.Sort(out.Skills)
	out.Warnings = w.list
	return out
}

type warnings struct{ list []SettingsWarning }

func (w *warnings) add(file, code, detail string) {
	if len(w.list) < MaxSettingsWarnings {
		w.list = append(w.list, SettingsWarning{File: printable(file), Code: code, Detail: printable(detail)})
	}
}

// usable reports whether f's content can be parsed, warning when it cannot.
func (w *warnings) usable(f SettingsFile) bool {
	switch {
	case f.Problem != "":
		w.add(f.Path, f.Problem, "")
	case len(f.Data) > MaxSettingsFile:
		w.add(f.Path, WarnTooLarge, strconv.Itoa(len(f.Data))+" bytes")
	case !utf8.Valid(f.Data):
		w.add(f.Path, WarnMalformed, "not UTF-8")
	default:
		return true
	}
	return false
}

// printable keeps printable ASCII of untrusted text for a warning (logs, UI), bounded.
func printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= maxWarningDetail {
			b.WriteString("…")
			break
		}
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

// ruleRe is a Claude Code permission rule: a tool name (mcp__server__tool included), optionally with a specifier.
var ruleRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,127}(\([^\x00-\x1f\x7f]*\))?$`)

// ValidClaudeRule reports whether r is a permission rule the platform passes on.
func ValidClaudeRule(r string) bool {
	return len(r) <= MaxSettingsRuleLen && utf8.ValidString(r) && ruleRe.MatchString(r)
}

// parseClaudeSettings takes permissions.allow/deny/ask of a Claude Code settings file. Maps, not structs, are decoded:
// encoding/json matches struct fields case-insensitively, Claude Code does not.
func parseClaudeSettings(file string, data []byte, src SettingsSource, w *warnings) ClaudeRules {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		w.add(file, WarnMalformed, "not a JSON object")
		return ClaudeRules{}
	}
	var out ClaudeRules
	for _, k := range slices.Sorted(maps.Keys(top)) {
		switch k {
		case "$schema":
		case "permissions":
			out = parseClaudePermissions(file, top[k], src, w)
		default:
			if src == SourceRepository {
				w.add(file, WarnIgnoredKey, k)
			}
		}
	}
	return out
}

func parseClaudePermissions(file string, raw json.RawMessage, src SettingsSource, w *warnings) ClaudeRules {
	var perms map[string]json.RawMessage
	if err := json.Unmarshal(raw, &perms); err != nil || perms == nil {
		w.add(file, WarnMalformed, "permissions is not an object")
		return ClaudeRules{}
	}
	var out ClaudeRules
	for _, k := range slices.Sorted(maps.Keys(perms)) {
		var dst *[]string
		switch k {
		case "allow":
			dst = &out.Allow
		case "deny":
			dst = &out.Deny
		case "ask":
			dst = &out.Ask
		default: // defaultMode, additionalDirectories, disableBypassPermissionsMode, …
			if src == SourceRepository {
				w.add(file, WarnIgnoredKey, "permissions."+k)
			}
			continue
		}
		var list []json.RawMessage
		if err := json.Unmarshal(perms[k], &list); err != nil {
			w.add(file, WarnMalformed, "permissions."+k+" is not an array")
			continue
		}
		for i, item := range list {
			var r string
			if err := json.Unmarshal(item, &r); err != nil || !ValidClaudeRule(r) {
				// By position only: a rule's text may hold what the logs must not (a token in a command line).
				w.add(file, WarnInvalidRule, "permissions."+k+"["+strconv.Itoa(i)+"]")
				continue
			}
			if slices.Contains(*dst, r) {
				continue
			}
			if len(*dst) == MaxSettingsRules {
				w.add(file, WarnTooMany, "permissions."+k)
				break
			}
			*dst = append(*dst, r)
		}
	}
	return out
}

// parseCodexConfig takes sandbox_mode and sandbox_workspace_write.network_access of a Codex config.toml. The parser
// reads the TOML structure (tables, dotted and quoted keys, strings, arrays, inline tables) without converting values
// it does not take; anything it cannot read makes the whole file ignored. A disagreement with Codex's own parser can
// only drop a value or record one the floor then filters (KIN-424): nothing read here is applied unchecked.
func parseCodexConfig(file string, data []byte, src SettingsSource, w *warnings) (CodexRules, []string, bool) {
	p := &tomlParser{s: string(data), line: 1, defined: map[string]bool{}}
	var out CodexRules
	var mcp []string // the MCP servers' names (top-level mcp_servers.<name>), in file order
	ignored := map[string]bool{}
	p.set = func(key []string, v tomlValue) {
		if len(key) >= 2 && key[0] == "mcp_servers" && !slices.Contains(mcp, key[1]) && len(mcp) < MaxSettingsRules {
			mcp = append(mcp, key[1])
		}
		full := strings.Join(key, ".")
		switch {
		case full == "sandbox_mode":
			if v.kind == tomlString && slices.Contains([]string{CodexReadOnly, CodexWorkspaceWrite, CodexDangerFullAccess}, v.str) {
				out.SandboxMode = v.str
			} else {
				w.add(file, WarnBadValue, full)
			}
		case full == "sandbox_workspace_write.network_access":
			if v.kind == tomlBool {
				b := v.b
				out.NetworkAccess = &b
			} else {
				w.add(file, WarnBadValue, full)
			}
		case v.kind == tomlTable:
		case src == SourceRepository:
			name := key[0] // a dropped key under the one table taken from is named in full
			if name == "sandbox_workspace_write" {
				name = full
			}
			if !ignored[name] {
				ignored[name] = true
				w.add(file, WarnIgnoredKey, name)
			}
		}
	}
	if err := p.parse(); err != nil {
		w.add(file, WarnMalformed, fmt.Sprintf("line %d: %v", p.line, err))
		return CodexRules{}, nil, false
	}
	return out, mcp, true
}

type tomlKind int

const (
	tomlOther tomlKind = iota
	tomlString
	tomlBool
	tomlTable // an inline table: its entries are recorded one by one
)

type tomlValue struct {
	kind tomlKind
	str  string
	b    bool
}

type tomlParser struct {
	s       string
	i       int
	line    int
	table   []string
	scope   string // a new one per [[array table]] entry: its keys may repeat the previous entry's
	defined map[string]bool
	set     func(key []string, v tomlValue)
}

func (p *tomlParser) eof() bool  { return p.i >= len(p.s) }
func (p *tomlParser) peek() byte { return p.s[p.i] }

func (p *tomlParser) skipSpace() {
	for !p.eof() && (p.peek() == ' ' || p.peek() == '\t') {
		p.i++
	}
}

// skipComment skips a comment up to (not including) the end of the line.
func (p *tomlParser) skipComment() {
	if !p.eof() && p.peek() == '#' {
		for !p.eof() && p.peek() != '\n' {
			p.i++
		}
	}
}

// endLine expects the end of a line (spaces and a comment allowed) or of the file.
func (p *tomlParser) endLine() error {
	p.skipSpace()
	p.skipComment()
	if p.eof() {
		return nil
	}
	if p.peek() == '\r' && p.i+1 < len(p.s) && p.s[p.i+1] == '\n' {
		p.i++
	}
	if p.peek() != '\n' {
		return fmt.Errorf("unexpected %q", p.peek())
	}
	p.i++
	p.line++
	return nil
}

// skipBlank skips spaces, comments and newlines (inside arrays).
func (p *tomlParser) skipBlank() {
	for !p.eof() {
		switch p.peek() {
		case ' ', '\t', '\r':
			p.i++
		case '\n':
			p.i++
			p.line++
		case '#':
			p.skipComment()
		default:
			return
		}
	}
}

func (p *tomlParser) parse() error {
	for {
		p.skipBlank()
		if p.eof() {
			return nil
		}
		if p.peek() == '[' {
			if err := p.header(); err != nil {
				return err
			}
			continue
		}
		key, err := p.key()
		if err != nil {
			return err
		}
		if err := p.keyValue(append(slices.Clone(p.table), key...), 0); err != nil {
			return err
		}
		if err := p.endLine(); err != nil {
			return err
		}
	}
}

func (p *tomlParser) header() error {
	p.i++ // [
	array := !p.eof() && p.peek() == '['
	if array {
		p.i++
	}
	p.skipSpace()
	key, err := p.key()
	if err != nil {
		return err
	}
	for _, c := range []bool{true, array} {
		if !c {
			continue
		}
		if p.eof() || p.peek() != ']' {
			return fmt.Errorf("unclosed table header")
		}
		p.i++
	}
	p.table, p.scope = key, ""
	if array {
		p.scope = strconv.Itoa(p.line)
	}
	return p.endLine()
}

// keyValue reads "= value" after key and records it.
func (p *tomlParser) keyValue(key []string, depth int) error {
	p.skipSpace()
	if p.eof() || p.peek() != '=' {
		return fmt.Errorf("expected '='")
	}
	p.i++
	p.skipSpace()
	full := p.scope + "\x01" + strings.Join(key, "\x00")
	if p.defined[full] {
		return fmt.Errorf("key defined twice")
	}
	p.defined[full] = true
	v, err := p.value(key, depth)
	if err != nil {
		return err
	}
	p.set(key, v)
	return nil
}

// key reads a dotted key of bare and quoted parts, then the spaces after it.
func (p *tomlParser) key() ([]string, error) {
	var parts []string
	for {
		p.skipSpace()
		if p.eof() {
			return nil, fmt.Errorf("expected a key")
		}
		var part string
		switch p.peek() {
		case '"':
			s, ok, err := p.basicString()
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, fmt.Errorf("invalid escape in a key")
			}
			part = s
		case '\'':
			s, err := p.literalString()
			if err != nil {
				return nil, err
			}
			part = s
		default:
			start := p.i
			for !p.eof() && isBareKey(p.peek()) {
				p.i++
			}
			if p.i == start {
				return nil, fmt.Errorf("expected a key")
			}
			part = p.s[start:p.i]
		}
		parts = append(parts, part)
		p.skipSpace()
		if p.eof() || p.peek() != '.' {
			return parts, nil
		}
		p.i++
	}
}

func isBareKey(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func (p *tomlParser) value(key []string, depth int) (tomlValue, error) {
	if depth > maxTOMLDepth {
		return tomlValue{}, fmt.Errorf("nested too deep")
	}
	if p.eof() {
		return tomlValue{}, fmt.Errorf("expected a value")
	}
	switch p.peek() {
	case '"':
		if strings.HasPrefix(p.s[p.i:], `"""`) {
			return tomlValue{}, p.multiline(`"""`, true)
		}
		s, ok, err := p.basicString()
		if !ok {
			return tomlValue{}, err // not taken: a known key gets bad_value
		}
		return tomlValue{kind: tomlString, str: s}, err
	case '\'':
		if strings.HasPrefix(p.s[p.i:], `'''`) {
			return tomlValue{}, p.multiline(`'''`, false)
		}
		s, err := p.literalString()
		return tomlValue{kind: tomlString, str: s}, err
	case '[':
		return tomlValue{}, p.array(depth)
	case '{':
		return tomlValue{kind: tomlTable}, p.inlineTable(key, depth)
	}
	start := p.i
	for !p.eof() && !strings.ContainsRune(" \t\r\n,]}#", rune(p.peek())) {
		p.i++
	}
	switch tok := p.s[start:p.i]; tok {
	case "":
		return tomlValue{}, fmt.Errorf("expected a value")
	case "true", "false":
		return tomlValue{kind: tomlBool, b: tok == "true"}, nil
	default: // numbers, dates: not taken
		return tomlValue{}, nil
	}
}

// basicString reads a one-line "…" string and decodes its TOML escapes (\" \\ \b \t \n \f \r \uXXXX \UXXXXXXXX);
// ok is false for any other escape (the value is then not taken).
func (p *tomlParser) basicString() (s string, ok bool, err error) {
	start := p.i
	p.i++
	for !p.eof() {
		switch p.peek() {
		case '\\':
			if p.i+1 < len(p.s) && p.s[p.i+1] == '\n' {
				return "", false, fmt.Errorf("unterminated string")
			}
			p.i += 2
			continue
		case '\n':
			return "", false, fmt.Errorf("unterminated string")
		case '"':
			p.i++
			s, ok := tomlUnescape(p.s[start+1 : p.i-1])
			return s, ok, nil
		}
		p.i++
	}
	return "", false, fmt.Errorf("unterminated string")
}

// tomlUnescape decodes the escapes of a basic string's content; ok is false for an escape TOML does not have.
func tomlUnescape(in string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' {
			b.WriteByte(in[i])
			continue
		}
		if i+1 >= len(in) {
			return "", false
		}
		i++
		switch c := in[i]; c {
		case '"', '\\':
			b.WriteByte(c)
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case 'u', 'U':
			n := 4
			if c == 'U' {
				n = 8
			}
			if i+1+n > len(in) {
				return "", false
			}
			var v rune
			for _, d := range in[i+1 : i+1+n] {
				h := hexDigit(d)
				if h < 0 || v > utf8.MaxRune {
					return "", false
				}
				v = v<<4 | h
			}
			if !utf8.ValidRune(v) {
				return "", false
			}
			b.WriteRune(v)
			i += n
		default:
			return "", false
		}
	}
	return b.String(), true
}

func (p *tomlParser) literalString() (string, error) {
	p.i++
	start := p.i
	for !p.eof() {
		switch p.peek() {
		case '\n':
			return "", fmt.Errorf("unterminated string")
		case '\'':
			s := p.s[start:p.i]
			p.i++
			return s, nil
		}
		p.i++
	}
	return "", fmt.Errorf("unterminated string")
}

// multiline skips a multi-line string (its value is never taken).
func (p *tomlParser) multiline(delim string, escapes bool) error {
	p.i += len(delim)
	for !p.eof() {
		switch {
		case escapes && p.peek() == '\\':
			p.i++
			if !p.eof() && p.peek() == '\n' {
				p.line++
			}
		case p.peek() == '\n':
			p.line++
		case strings.HasPrefix(p.s[p.i:], delim):
			p.i += len(delim)
			for !p.eof() && p.peek() == delim[0] { // up to two quotes may end the content
				p.i++
			}
			return nil
		}
		p.i++
	}
	return fmt.Errorf("unterminated string")
}

func (p *tomlParser) array(depth int) error {
	p.i++ // [
	for {
		p.skipBlank()
		if p.eof() {
			return fmt.Errorf("unterminated array")
		}
		if p.peek() == ']' {
			p.i++
			return nil
		}
		// An array's elements are values, not keys of the table: they are never taken.
		if _, err := p.value(nil, depth+1); err != nil {
			return err
		}
		p.skipBlank()
		if p.eof() {
			return fmt.Errorf("unterminated array")
		}
		switch p.peek() {
		case ',':
			p.i++
		case ']':
		default:
			return fmt.Errorf("expected ',' or ']'")
		}
	}
}

func (p *tomlParser) inlineTable(key []string, depth int) error {
	p.i++ // {
	for {
		p.skipSpace()
		if p.eof() {
			return fmt.Errorf("unterminated inline table")
		}
		if p.peek() == '}' {
			p.i++
			return nil
		}
		k, err := p.key()
		if err != nil {
			return err
		}
		if key == nil { // inside an array: checked, not recorded
			if err := p.skipKeyValue(depth); err != nil {
				return err
			}
		} else if err := p.keyValue(append(slices.Clone(key), k...), depth+1); err != nil {
			return err
		}
		p.skipSpace()
		if p.eof() {
			return fmt.Errorf("unterminated inline table")
		}
		switch p.peek() {
		case ',':
			p.i++
		case '}':
		default:
			return fmt.Errorf("expected ',' or '}'")
		}
	}
}

// skipKeyValue reads "= value" of an inline table inside an array without recording it.
func (p *tomlParser) skipKeyValue(depth int) error {
	p.skipSpace()
	if p.eof() || p.peek() != '=' {
		return fmt.Errorf("expected '='")
	}
	p.i++
	p.skipSpace()
	_, err := p.value(nil, depth+1)
	return err
}

// hexDigit is the value of a hexadecimal digit, -1 for another rune.
func hexDigit(r rune) rune {
	switch {
	case r >= '0' && r <= '9':
		return r - '0'
	case r >= 'a' && r <= 'f':
		return r - 'a' + 10
	case r >= 'A' && r <= 'F':
		return r - 'A' + 10
	}
	return -1
}
