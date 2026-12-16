//go:build unix

package cliagent

import (
	"os"
	"path/filepath"
	"slices"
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

// resumeFixture is a Resume with a store, a host home for Claude and Codex, and its index, all in temporary dirs.
type resumeFixture struct {
	r                 *Resume
	root, home, codex string
}

func newResumeFixture(t *testing.T) resumeFixture {
	t.Helper()
	f := resumeFixture{root: t.TempDir(), home: t.TempDir(), codex: t.TempDir()}
	f.r = &Resume{Store: &SessionStore{Root: f.root}, Index: filepath.Join(t.TempDir(), "index"), Agents: &Agents{Adapters: map[string]*Adapter{
		domain.AgentClaude: {Dialect: Claude{}, Config: Config{Home: f.home}},
		domain.AgentCodex:  {Dialect: Codex{}, Config: Config{Home: f.home, Env: []string{"CODEX_HOME=" + f.codex}}}}}}
	return f
}

// claudeBase is where a run keeps its Claude transcripts.
func (f resumeFixture) claudeBase(confined bool) string {
	if confined {
		return filepath.Join(f.root, "P1", "T1", domain.AgentClaude)
	}
	return filepath.Join(f.home, ".claude/projects")
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

// KIN-418 AC: a chat turn resumes the Claude session an attempt of its task ran, from the task's store (sandboxed) or
// the CLI's home; the transcript is copied to the turn's directory, untouched, and the copy with everything the turn
// wrote there is removed when the turn ends.
func TestClaudeSessionIsResumableFromTheTurnsDirectory(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{true, false} {
		f := newResumeFixture(t)
		base := f.claudeBase(confined)
		attemptDir := "/ws/acme/app/T1--S1"
		write(t, filepath.Join(base, ClaudeProjectDir(attemptDir), "sess-1.jsonl"), `{"type":"user"}`+"\n")
		state := t.TempDir()
		q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: state, Confined: confined}
		if f.r.Resumable(q) {
			t.Fatalf("confined=%v: a session no attempt of the task recorded is resumable", confined)
		}
		f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1",
			Workdir: attemptDir, Confined: confined})
		if !f.r.Resumable(q) {
			t.Fatalf("confined=%v: the attempt's session was not found", confined)
		}
		real, err := filepath.EvalSymlinks(state)
		if err != nil {
			t.Fatal(err)
		}
		copied := filepath.Join(base, ClaudeProjectDir(filepath.Join(real, "work")), "sess-1.jsonl")
		if b, err := os.ReadFile(copied); err != nil || string(b) != `{"type":"user"}`+"\n" {
			t.Fatalf("confined=%v: copy %q, %v", confined, b, err)
		}
		write(t, filepath.Join(filepath.Dir(copied), "turn-own.jsonl"), "the turn's answer")
		f.r.Forget(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: state,
			Confined: confined, Resumed: true})
		if got := entries(t, base); !slices.Equal(got, []string{ClaudeProjectDir(attemptDir)}) {
			t.Fatalf("confined=%v: left after the turn: %v", confined, got)
		}
		if !regularFile(filepath.Join(base, ClaudeProjectDir(attemptDir), "sess-1.jsonl")) {
			t.Fatal("the attempt's transcript is gone")
		}
	}
}

// KIN-418 (security): a host chat turn never resumes a session the runner did not record for this task: another
// task's session, the operator's own sessions on this machine, a sandboxed attempt's id, or anything not a regular
// file where the attempt ran.
func TestResumeOnlyTheTasksOwnSessions(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	base := f.claudeBase(false)
	state := t.TempDir()
	write(t, filepath.Join(base, "-home-owner-personal", "personal-1.jsonl"), "the owner's own chat")
	write(t, filepath.Join(base, ClaudeProjectDir("/ws/acme/app/T2--S1"), "other-1.jsonl"), "another task")
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T2", Agent: domain.AgentClaude, Session: "other-1", Workdir: "/ws/acme/app/T2--S1"})
	// T1 recorded its attempt in its own directory, where only a symlink to a file outside lies.
	outside := filepath.Join(t.TempDir(), "secret.jsonl")
	write(t, outside, "secret")
	link := filepath.Join(base, ClaudeProjectDir("/ws/acme/app/T1--S1"), "linked-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "linked-1", Workdir: "/ws/acme/app/T1--S1"})
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "boxed-1", Workdir: "/ws/acme/app/T1--S1",
		Confined: true})
	write(t, filepath.Join(base, ClaudeProjectDir("/ws/acme/app/T1--S1"), "boxed-1.jsonl"), "a host file of the same name")
	for _, id := range []string{"personal-1", "other-1", "linked-1", "boxed-1", "../../x"} {
		q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: id, Dir: state}
		if f.r.Resumable(q) {
			t.Errorf("%s is resumable for T1", id)
		}
	}
	f.r.ForgetTask("P1", "T2")
	if f.r.Resumable(app.SessionQuery{Project: "P1", Task: "T2", Agent: domain.AgentClaude, Session: "other-1", Dir: state}) {
		t.Error("a purged task's session is resumable")
	}
}

// KIN-418: in the task's store a copy that would take it over its quota is not made: the turn starts fresh.
func TestResumeCopyKeepsTheStoreWithinItsQuota(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	f.r.Store.Limit = 1000
	base := f.claudeBase(true)
	write(t, filepath.Join(base, ClaudeProjectDir("/ws/a"), "sess-1.jsonl"), strings.Repeat("x", 600))
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Workdir: "/ws/a", Confined: true})
	if f.r.Resumable(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentClaude, Session: "sess-1", Dir: t.TempDir(), Confined: true}) {
		t.Fatal("copied past the store's quota")
	}
	if got := entries(t, base); len(got) != 1 {
		t.Fatalf("store holds %v", got)
	}
}

// KIN-418 AC: Codex finds a recorded rollout by id in the dated directories, in CODEX_HOME when the operator set one; a
// turn's own fresh rollout is removed when it ends, the attempt's never.
func TestCodexSessionIsFoundByID(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	rollout := filepath.Join(f.codex, "sessions/2026/12/15/rollout-2026-12-15T10-00-00-0199a-b2.jsonl")
	write(t, rollout, "{}\n")
	q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199a-b2", Dir: t.TempDir()}
	if f.r.Resumable(q) {
		t.Fatal("an unrecorded rollout is resumable")
	}
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199a-b2", Workdir: "/ws/a"})
	if !f.r.Resumable(q) {
		t.Fatal("the rollout was not found")
	}
	q.Resumed = true
	f.r.Forget(q)
	if !regularFile(rollout) {
		t.Fatal("the attempt's rollout was removed")
	}
	fresh := filepath.Join(f.codex, "sessions/2026/12/16/rollout-2026-12-16T10-00-00-0199c-d4.jsonl")
	write(t, fresh, "{}\n")
	f.r.Forget(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199c-d4", Dir: t.TempDir()})
	if regularFile(fresh) {
		t.Fatal("the turn's fresh rollout stayed")
	}
}

// KIN-418 AC: a chat turn's command line per dialect, exactly: read-only with the write, shell, network and subagent
// tools denied, the repository's settings, hooks and MCP servers off, the attempt's session resumed, never the bypass
// or an outbox.
func TestChatTurnArgs(t *testing.T) {
	t.Parallel()
	req := domain.AgentRequest{Agent: domain.AgentClaude, Workdir: "/ws/turn", PromptFile: "/state/prompt.md", Resume: "sess-1",
		Model: "sonnet", Timeout: domain.DefaultChatTimeout, Outputs: "/state/outbox"}
	want := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "default", "--disallowedTools",
		"Edit,MultiEdit,Write,NotebookEdit,Bash,WebFetch,WebSearch,Task", "--setting-sources", "user", "--settings",
		`{"disableAllHooks":true}`, "--strict-mcp-config", "--model", "sonnet", "--resume", "sess-1"}
	if got := (Claude{}).Args(req, domain.PermissionsReadOnly); !slices.Equal(got, want) {
		t.Errorf("claude args\n got %q\nwant %q", got, want)
	}
	req.Agent = domain.AgentCodex
	want = []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", "read-only", "-c", `projects={"/ws/turn"={trust_level="untrusted"}}`, "-c", "features.hooks=false", "--model",
		"sonnet", "resume", "sess-1", "-"}
	if got := (Codex{}).Args(req, domain.PermissionsReadOnly); !slices.Equal(got, want) {
		t.Errorf("codex args\n got %q\nwant %q", got, want)
	}
}
