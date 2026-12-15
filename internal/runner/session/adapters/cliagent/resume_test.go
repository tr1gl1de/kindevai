//go:build unix

package cliagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeProjectDir(t *testing.T) {
	t.Parallel()
	if got := ClaudeProjectDir("/home/u/.data/work_1"); got != "-home-u--data-work-1" {
		t.Fatalf("ClaudeProjectDir = %q", got)
	}
}

// KIN-418 AC: a chat turn resumes the attempt's Claude session from the task's store (sandboxed) or the CLI's home;
// the transcript the attempt left under its own worktree is copied to the turn's working directory, untouched.
func TestClaudeSessionIsResumableFromTheTurnsDirectory(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{true, false} {
		root, home, state := t.TempDir(), t.TempDir(), t.TempDir()
		r := &Resume{Store: &SessionStore{Root: root}, Agents: &Agents{Adapters: map[string]*Adapter{
			domain.AgentClaude: {Dialect: Claude{}, Config: Config{Home: home}}}}}
		base := filepath.Join(home, ".claude/projects")
		if confined {
			base = filepath.Join(root, "P1", "T1", domain.AgentClaude)
		}
		write(t, filepath.Join(base, "-ws-acme-app-T1--S1", "sess-1.jsonl"), `{"type":"user"}`+"\n")
		real, err := filepath.EvalSymlinks(state)
		if err != nil {
			t.Fatal(err)
		}
		q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: state, Confined: confined}
		if !r.Resumable(q) {
			t.Fatalf("confined=%v: the attempt's session was not found", confined)
		}
		copied := filepath.Join(base, ClaudeProjectDir(filepath.Join(real, "work")), "sess-1.jsonl")
		if b, err := os.ReadFile(copied); err != nil || string(b) != `{"type":"user"}`+"\n" {
			t.Fatalf("confined=%v: copy %q, %v", confined, b, err)
		}
		if !regularFile(filepath.Join(base, "-ws-acme-app-T1--S1", "sess-1.jsonl")) {
			t.Fatal("the original transcript is gone")
		}
		if !r.Resumable(q) { // the second turn finds its copy
			t.Fatal("not resumable a second time")
		}
		q.Session = "sess-2"
		if r.Resumable(q) {
			t.Fatalf("confined=%v: an unknown session is resumable", confined)
		}
	}
}

// KIN-418: nothing outside the store or home is ever looked for, and a symlinked transcript is not followed.
func TestResumeRefusesWhatItMustNotRead(t *testing.T) {
	t.Parallel()
	root, state, outside := t.TempDir(), t.TempDir(), t.TempDir()
	r := &Resume{Store: &SessionStore{Root: root}}
	base := filepath.Join(root, "P1", "T1", domain.AgentClaude)
	write(t, filepath.Join(outside, "secret.jsonl"), "secret")
	if err := os.MkdirAll(filepath.Join(base, "-x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.jsonl"), filepath.Join(base, "-x", "sess-1.jsonl")); err != nil {
		t.Fatal(err)
	}
	for _, q := range []app.SessionQuery{
		{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: state, Confined: true},
		{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "../../x", Dir: state, Confined: true},
		{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: state}, // no adapters: no home
		{Project: "P1", Task: "T1", Agent: "zcode", Session: "sess-1", Dir: state, Confined: true},
	} {
		if r.Resumable(q) {
			t.Fatalf("resumable: %+v", q)
		}
	}
}

// KIN-418 AC: Codex finds its rollout by id in the dated directories, in CODEX_HOME when the operator set one.
func TestCodexSessionIsFoundByID(t *testing.T) {
	t.Parallel()
	home, codexHome := t.TempDir(), t.TempDir()
	r := &Resume{Agents: &Agents{Adapters: map[string]*Adapter{
		domain.AgentCodex: {Dialect: Codex{}, Config: Config{Home: home, Env: []string{"CODEX_HOME=" + codexHome}}}}}}
	write(t, filepath.Join(codexHome, "sessions/2026/12/15/rollout-2026-12-15T10-00-00-0199a-b2.jsonl"), "{}\n")
	q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199a-b2", Dir: t.TempDir()}
	if !r.Resumable(q) {
		t.Fatal("the rollout was not found")
	}
	q.Session = "0199a-b3"
	if r.Resumable(q) {
		t.Fatal("another id is resumable")
	}
}

// KIN-418 AC: a chat turn's command line per dialect: read-only, the repository's settings, hooks and MCP servers
// off, the attempt's session resumed, never the bypass or an outbox.
func TestChatTurnArgs(t *testing.T) {
	t.Parallel()
	req := domain.AgentRequest{Agent: domain.AgentClaude, Workdir: "/ws/turn", PromptFile: "/state/prompt.md", Resume: "sess-1",
		Model: "sonnet", Timeout: domain.DefaultChatTimeout, Outputs: "/state/outbox"}
	claude := strings.Join(Claude{}.Args(req, domain.PermissionsReadOnly), " ")
	for _, want := range []string{"--permission-mode default", "--disallowedTools Edit,MultiEdit,Write,NotebookEdit,Bash",
		"--setting-sources user", `"disableAllHooks":true`, "--strict-mcp-config", "--resume sess-1"} {
		if !strings.Contains(claude, want) {
			t.Errorf("claude args %q lack %q", claude, want)
		}
	}
	if strings.Contains(claude, "dangerously") || strings.Contains(claude, "/state/outbox") || strings.Contains(claude, "acceptEdits") {
		t.Errorf("claude args %q", claude)
	}
	req.Agent = domain.AgentCodex
	codex := strings.Join(Codex{}.Args(req, domain.PermissionsReadOnly), " ")
	if !strings.Contains(codex, "--sandbox read-only") || !strings.HasSuffix(codex, "resume sess-1 -") ||
		strings.Contains(codex, "dangerously") || strings.Contains(codex, "writable_roots") {
		t.Errorf("codex args %q", codex)
	}
}
