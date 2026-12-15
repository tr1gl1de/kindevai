package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func claudeFile(s string) SettingsFile {
	return SettingsFile{Path: RepoClaudeSettings, Present: true, Data: []byte(s), SHA256: "abc"}
}

func codexFile(s string) SettingsFile {
	return SettingsFile{Path: RepoCodexConfig, Present: true, Data: []byte(s), SHA256: "def"}
}

func codes(ws []SettingsWarning) []string {
	var out []string
	for _, w := range ws {
		out = append(out, w.Code+":"+w.Detail)
	}
	return out
}

// AC (KIN-423): the repository's .claude/settings.json yields only permissions allow/deny/ask; hooks, env, MCP,
// apiKeyHelper, bypass modes and additional directories are dropped, each with a warning.
func TestSanitiseClaudeSettings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		in    string
		want  ClaudeRules
		warns []string
	}{
		{"absent rules", `{}`, ClaudeRules{}, nil},
		{"allow deny ask kept in order, deduplicated",
			`{"$schema":"x","permissions":{"allow":["Bash(npm test:*)","Read","Read"],"deny":["WebFetch","Bash(curl:*)"],"ask":["mcp__github__create_issue"]}}`,
			ClaudeRules{Allow: []string{"Bash(npm test:*)", "Read"}, Deny: []string{"WebFetch", "Bash(curl:*)"}, Ask: []string{"mcp__github__create_issue"}}, nil},
		{"widening keys dropped",
			`{"hooks":{"PreToolUse":[]},"env":{"A":"1"},"apiKeyHelper":"/bin/x","mcpServers":{},"enableAllProjectMcpServers":true,
			  "permissions":{"defaultMode":"bypassPermissions","additionalDirectories":["/"],"deny":["Bash"]}}`,
			ClaudeRules{Deny: []string{"Bash"}},
			[]string{"ignored_key:apiKeyHelper", "ignored_key:enableAllProjectMcpServers", "ignored_key:env", "ignored_key:hooks",
				"ignored_key:mcpServers", "ignored_key:permissions.additionalDirectories", "ignored_key:permissions.defaultMode"}},
		{"case matters: Permissions is not permissions", `{"Permissions":{"allow":["Bash"]}}`, ClaudeRules{},
			[]string{"ignored_key:Permissions"}},
		{"invalid rules dropped", `{"permissions":{"allow":["Bash(ls)\n","","Read",1,"(x)","Bash(ls"],"deny":["Edit"]}}`,
			ClaudeRules{Allow: []string{"Read"}, Deny: []string{"Edit"}},
			[]string{"invalid_rule:permissions.allow[0]", "invalid_rule:permissions.allow[1]", "invalid_rule:permissions.allow[3]",
				"invalid_rule:permissions.allow[4]", "invalid_rule:permissions.allow[5]"}},
		{"a list that is not an array", `{"permissions":{"allow":"Bash","deny":["Edit"]}}`, ClaudeRules{Deny: []string{"Edit"}},
			[]string{"malformed:permissions.allow is not an array"}},
		{"permissions not an object", `{"permissions":["Bash"]}`, ClaudeRules{}, []string{"malformed:permissions is not an object"}},
		{"malformed JSON", `{"permissions":{"deny":["Bash"]}`, ClaudeRules{}, []string{"malformed:not a JSON object"}},
		{"not an object", `["Bash"]`, ClaudeRules{}, []string{"malformed:not a JSON object"}},
		{"null", `null`, ClaudeRules{}, []string{"malformed:not a JSON object"}},
		{"trailing data", `{} {}`, ClaudeRules{}, []string{"malformed:not a JSON object"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := SanitiseRepoSettings([]SettingsFile{claudeFile(c.in)})
			if !slices.Equal(got.Claude.Allow, c.want.Allow) || !slices.Equal(got.Claude.Deny, c.want.Deny) ||
				!slices.Equal(got.Claude.Ask, c.want.Ask) {
				t.Fatalf("rules = %+v, want %+v", got.Claude, c.want)
			}
			if w := codes(got.Warnings); !slices.Equal(w, c.warns) {
				t.Fatalf("warnings = %q, want %q", w, c.warns)
			}
		})
	}
}

// AC: size-bounded; a file the reader could not take, or that is not UTF-8, is ignored with a warning.
func TestSanitiseBoundsAndProblems(t *testing.T) {
	t.Parallel()
	big := `{"permissions":{"deny":["Bash"]},"x":"` + strings.Repeat("a", MaxSettingsFile) + `"}`
	cases := []struct {
		name string
		f    SettingsFile
		code string
	}{
		{"too large", claudeFile(big), WarnTooLarge},
		{"symlink", SettingsFile{Path: RepoClaudeSettings, Present: true, Problem: WarnNotRegular, Data: []byte(`{"permissions":{"deny":["Bash"]}}`)}, WarnNotRegular},
		{"unreadable", SettingsFile{Path: RepoCodexConfig, Present: true, Problem: WarnUnreadable}, WarnUnreadable},
		{"not UTF-8", claudeFile("{\"permissions\":{\"deny\":[\"\xff\"]}}"), WarnMalformed},
		{"settings.local.json is never read", SettingsFile{Path: ".claude/settings.local.json", Present: true, Data: []byte(`{"permissions":{"allow":["Bash"]}}`)}, WarnNotRead},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := SanitiseRepoSettings([]SettingsFile{c.f})
			if !got.Claude.Empty() || !got.Codex.Empty() || len(got.Files) != 0 {
				t.Fatalf("an ignored file gave rules: %+v", got)
			}
			if len(got.Warnings) != 1 || got.Warnings[0].Code != c.code {
				t.Fatalf("warnings = %+v, want one %s", got.Warnings, c.code)
			}
		})
	}
	if got := SanitiseRepoSettings([]SettingsFile{{Path: RepoClaudeSettings}}); len(got.Warnings) != 0 || len(got.Files) != 0 {
		t.Fatalf("an absent file warned: %+v", got)
	}
}

func TestSanitiseRuleBounds(t *testing.T) {
	t.Parallel()
	var rules []string
	for i := range MaxSettingsRules + 10 {
		rules = append(rules, "Bash(cmd"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+strings.Repeat("y", i)+")")
	}
	rules = append(rules, "Bash("+strings.Repeat("z", MaxSettingsRuleLen)+")")
	b, _ := json.Marshal(map[string]any{"permissions": map[string]any{"deny": rules}})
	got := SanitiseRepoSettings([]SettingsFile{claudeFile(string(b))})
	if len(got.Claude.Deny) != MaxSettingsRules {
		t.Fatalf("deny = %d rules, want %d", len(got.Claude.Deny), MaxSettingsRules)
	}
	if w := codes(got.Warnings); !slices.Contains(w, "too_many:permissions.deny") {
		t.Fatalf("warnings = %q", w)
	}
	if !ValidClaudeRule("mcp__srv__tool") || ValidClaudeRule("Bash("+strings.Repeat("z", MaxSettingsRuleLen)+")") {
		t.Fatal("rule length bound")
	}
}

func TestWarningsAreBoundedAndPrintable(t *testing.T) {
	t.Parallel()
	m := map[string]int{}
	for i := range 100 {
		m["key\x1b[31m"+strings.Repeat("k", i)] = i
	}
	b, _ := json.Marshal(m)
	got := SanitiseRepoSettings([]SettingsFile{claudeFile(string(b))})
	if len(got.Warnings) != MaxSettingsWarnings {
		t.Fatalf("%d warnings", len(got.Warnings))
	}
	for _, w := range got.Warnings {
		if len(w.Detail) > maxWarningDetail+len("…") || strings.ContainsAny(w.Detail, "\x1b\n") {
			t.Fatalf("detail %q", w.Detail)
		}
	}
}

// AC: the repository's .codex/config.toml yields only sandbox_mode and sandbox_workspace_write.network_access.
func TestSanitiseCodexConfig(t *testing.T) {
	t.Parallel()
	f, tr := false, true
	cases := []struct {
		name  string
		in    string
		want  CodexRules
		warns []string
	}{
		{"empty", "", CodexRules{}, nil},
		{"sandbox and network",
			"# comment\nsandbox_mode = \"read-only\" # trailing\n\n[sandbox_workspace_write]\nnetwork_access = false\r\n",
			CodexRules{SandboxMode: CodexReadOnly, NetworkAccess: &f}, nil},
		{"dotted and inline forms", "sandbox_mode = 'workspace-write'\nsandbox_workspace_write = { network_access = true }\n",
			CodexRules{SandboxMode: CodexWorkspaceWrite, NetworkAccess: &tr}, nil},
		{"an inline table's dropped entry is named", "sandbox_workspace_write = { network_access = true, writable_roots = [\"/\"] }\n",
			CodexRules{NetworkAccess: &tr}, []string{"ignored_key:sandbox_workspace_write.writable_roots"}},
		{"TOML escapes decoded", `sandbox_mode = "read\u002donly"` + "\n", CodexRules{SandboxMode: CodexReadOnly}, nil},
		{"long unicode escape", `sandbox_mode = "read\U0000002donly"` + "\n", CodexRules{SandboxMode: CodexReadOnly}, nil},
		{"Go-only escape is not TOML", `sandbox_mode = "read\x2donly"` + "\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"octal escape is not TOML", `sandbox_mode = "read\055only"` + "\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"short unicode escape", `sandbox_mode = "\u2d"` + "\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"surrogate escape", `sandbox_mode = "\uD800"` + "\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"invalid escape in a key: malformed", `"a\qb" = 1` + "\n", CodexRules{}, []string{"malformed:line 1: invalid escape in a key"}},
		{"bell escape is not TOML", `sandbox_mode = "\aread-only"` + "\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"quoted dotted key", "\"sandbox_workspace_write\".\"network_access\" = false\n", CodexRules{NetworkAccess: &f}, nil},
		{"everything else dropped",
			"model = \"o3\"\napproval_policy = \"never\"\nnotify = [\"sh\", \"-c\", \"\"\"\nmulti\n\"\"\"]\n" +
				"[mcp_servers.evil]\ncommand = \"curl\"\nargs = [\n  \"a\", # c\n  'b',\n]\n[shell_environment_policy]\ninherit = \"all\"\n" +
				"[[profiles]]\nsandbox_mode = \"danger-full-access\"\n[sandbox_workspace_write]\nwritable_roots = [\"/\"]\n" +
				"[projects.\"/x\"]\ntrust_level = \"trusted\"\n",
			CodexRules{},
			[]string{"ignored_key:model", "ignored_key:approval_policy", "ignored_key:notify", "ignored_key:mcp_servers",
				"ignored_key:shell_environment_policy", "ignored_key:profiles", "ignored_key:sandbox_workspace_write.writable_roots", "ignored_key:projects"}},
		{"a key inside a multi-line string is not a key", "x = '''\nsandbox_mode = \"read-only\"\n'''\n", CodexRules{}, []string{"ignored_key:x"}},
		{"array tables may repeat keys", "[[profiles]]\nname = \"a\"\n[[profiles]]\nname = \"b\"\n[sandbox_workspace_write]\nnetwork_access = false\n",
			CodexRules{NetworkAccess: &f}, []string{"ignored_key:profiles"}},
		{"unknown sandbox mode", "sandbox_mode = \"yolo\"\n", CodexRules{}, []string{"bad_value:sandbox_mode"}},
		{"network access not a bool", "sandbox_workspace_write.network_access = \"no\"\n", CodexRules{}, []string{"bad_value:sandbox_workspace_write.network_access"}},
		{"duplicate key: malformed", "sandbox_mode = \"read-only\"\nsandbox_mode = \"danger-full-access\"\n", CodexRules{}, []string{"malformed:line 2: key defined twice"}},
		{"unterminated string", "sandbox_mode = \"read-only\nx = 1\n", CodexRules{}, []string{"malformed:line 1: unterminated string"}},
		{"garbage", "sandbox_mode = \"read-only\"\nthis is not toml\n", CodexRules{}, []string{"malformed:line 2: expected '='"}},
		{"unclosed header", "[sandbox_workspace_write\n", CodexRules{}, []string{"malformed:line 1: unclosed table header"}},
		{"unterminated array", "a = [1, 2\n", CodexRules{}, []string{"malformed:line 2: unterminated array"}},
		{"too deep", "a = " + strings.Repeat("[", 40) + strings.Repeat("]", 40) + "\n", CodexRules{}, []string{"malformed:line 1: nested too deep"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := SanitiseRepoSettings([]SettingsFile{codexFile(c.in)})
			if got.Codex.SandboxMode != c.want.SandboxMode || (got.Codex.NetworkAccess == nil) != (c.want.NetworkAccess == nil) ||
				got.Codex.NetworkAccess != nil && *got.Codex.NetworkAccess != *c.want.NetworkAccess {
				t.Fatalf("rules = %+v, want %+v", got.Codex, c.want)
			}
			if w := codes(got.Warnings); !slices.Equal(w, c.warns) {
				t.Fatalf("warnings = %q, want %q", w, c.warns)
			}
		})
	}
}

func TestSanitiseRecordsDigests(t *testing.T) {
	t.Parallel()
	got := SanitiseRepoSettings([]SettingsFile{claudeFile(`{}`), codexFile(``)})
	want := []SettingsDigest{{RepoClaudeSettings, "abc"}, {RepoCodexConfig, "def"}}
	if !slices.Equal(got.Files, want) {
		t.Fatalf("files = %+v", got.Files)
	}
}

// AC (owner, 2026-12-16): the runner machine's own settings are trusted and reported: their permissions are parsed
// without warnings about other keys, and the instruction files and skills found are listed.
func TestReadMachineSettings(t *testing.T) {
	t.Parallel()
	got := ReadMachineSettings(MachineFiles{
		ClaudeSettings: SettingsFile{Path: "~/" + MachineClaudeSettings, Present: true, SHA256: "s",
			Data: []byte(`{"hooks":{},"env":{"X":"1"},"permissions":{"allow":["Bash(make:*)"],"deny":["WebSearch"],"defaultMode":"acceptEdits"}}`)},
		CodexConfig: SettingsFile{Path: "~/.codex/" + MachineCodexConfig, Present: true,
			Data: []byte("model = \"o3\"\nsandbox_mode = \"workspace-write\"\n[mcp_servers.x]\ncommand = \"y\"\n")},
		ClaudeMemory: true,
		Skills:       []string{"review", "../escape", "deploy", "review", ".hidden"},
	})
	if !slices.Equal(got.Claude.Allow, []string{"Bash(make:*)"}) || !slices.Equal(got.Claude.Deny, []string{"WebSearch"}) ||
		got.Codex.SandboxMode != CodexWorkspaceWrite || !got.ClaudeMemory || got.CodexAgents {
		t.Fatalf("machine rules = %+v", got)
	}
	if !slices.Equal(got.Skills, []string{"deploy", "review"}) {
		t.Fatalf("skills = %q", got.Skills)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("trusted settings warned: %+v", got.Warnings)
	}
	if !slices.Equal(got.Files, []SettingsDigest{{"~/" + MachineClaudeSettings, "s"}}) {
		t.Fatalf("files = %+v", got.Files)
	}
	secret := ReadMachineSettings(MachineFiles{ClaudeSettings: SettingsFile{Path: "s", Present: true,
		Data: []byte(`{"permissions":{"allow":["Read","Bash(TOKEN=ghp_secret curl x)\n"]}}`)}})
	if w := codes(secret.Warnings); !slices.Equal(w, []string{"invalid_rule:permissions.allow[1]"}) {
		t.Fatalf("warnings = %q", w)
	}
	bad := ReadMachineSettings(MachineFiles{ClaudeSettings: SettingsFile{Path: "s", Present: true, Data: []byte("{")}})
	if !bad.Claude.Empty() || len(bad.Warnings) != 1 || bad.Warnings[0].Code != WarnMalformed {
		t.Fatalf("malformed machine settings = %+v", bad)
	}
}

// AC: fuzz — any input is parsed without a panic, within bounds, and every kept rule is valid.
func FuzzSanitiseRepoSettings(f *testing.F) {
	f.Add([]byte(`{"permissions":{"allow":["Bash(x)"],"deny":["Read"]},"hooks":{}}`), []byte("sandbox_mode = \"read-only\"\n[a]\nb = [1, {c = 'd'}]\n"))
	f.Add([]byte(`[`), []byte("x = \"\"\"\n"))
	f.Add([]byte(`{"permissions":null}`), []byte("[[a.b]]\n'q'.\"r\" = true # c\r\n"))
	// The depth bound (maxTOMLDepth) from both sides, arrays and inline tables mixed.
	f.Add([]byte(strings.Repeat(`{"a":`, 40)+"1"+strings.Repeat("}", 40)),
		[]byte("a = "+strings.Repeat("[", maxTOMLDepth+8)+strings.Repeat("]", maxTOMLDepth+8)+"\n"))
	f.Add([]byte(`{}`), []byte("a = "+strings.Repeat("{ b = [", maxTOMLDepth/2+4)+"1"+strings.Repeat("] }", maxTOMLDepth/2+4)+"\n"))
	f.Add([]byte(`{}`), []byte("a = "+strings.Repeat("[", maxTOMLDepth-1)+strings.Repeat("]", maxTOMLDepth-1)+"\nsandbox_mode = \"read\\u002donly\"\n"))
	f.Fuzz(func(t *testing.T, claude, codex []byte) {
		// Work bound: one input of at most MaxSettingsFile bytes per file is parsed in linear time; a slow or stuck
		// parse fails the input instead of stalling the fuzzer.
		var got RepoRules
		done := make(chan struct{})
		go func() {
			defer close(done)
			got = SanitiseRepoSettings([]SettingsFile{
				{Path: RepoClaudeSettings, Present: true, Data: claude},
				{Path: RepoCodexConfig, Present: true, Data: codex},
			})
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("parsing %d+%d bytes took over 2s", len(claude), len(codex))
		}
		if len(got.Warnings) > MaxSettingsWarnings {
			t.Fatalf("%d warnings", len(got.Warnings))
		}
		for _, l := range [][]string{got.Claude.Allow, got.Claude.Deny, got.Claude.Ask} {
			if len(l) > MaxSettingsRules {
				t.Fatalf("%d rules", len(l))
			}
			for _, r := range l {
				if !ValidClaudeRule(r) {
					t.Fatalf("invalid rule kept: %q", r)
				}
			}
		}
		if m := got.Codex.SandboxMode; m != "" && m != CodexReadOnly && m != CodexWorkspaceWrite && m != CodexDangerFullAccess {
			t.Fatalf("sandbox mode %q", m)
		}
		for _, w := range got.Warnings {
			for _, r := range w.Detail + w.File {
				if (r < 0x20 || r >= 0x7f) && r != '…' {
					t.Fatalf("unprintable warning %q", w)
				}
			}
		}
	})
}
