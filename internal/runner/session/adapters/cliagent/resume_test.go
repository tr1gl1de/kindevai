//go:build unix

package cliagent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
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

// KIN-418 AC: Codex finds a recorded rollout by id in the dated directories of the task's store (KIN-455: on the host
// too, never in the operator's CODEX_HOME); a rollout that is there but not recorded is not resumable, and the
// attempt's rollout stays when a turn ends (a turn's own rollout is in its own CODEX_HOME).
func TestCodexSessionIsFoundByID(t *testing.T) {
	t.Parallel()
	f := newCodexSessionsFixture(t)
	write(t, rolloutAt(f.base("T1"), "2026/12/14", "0199a-b1"), meta("0199a-b1", ""))
	if f.resumable("T1", "0199a-b1", false) {
		t.Fatal("an unrecorded rollout is resumable")
	}
	f.attempt(t, "T1", "", "0199a-b2", "2026/12/15", meta("0199a-b2", ""), false)
	if !f.resumable("T1", "0199a-b2", false) {
		t.Fatal("the rollout was not found")
	}
	f.r.Forget(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199a-b2", Resumed: true,
		Dir: t.TempDir()})
	if !regularFile(rolloutAt(f.base("T1"), "2026/12/15", "0199a-b2")) {
		t.Fatal("the attempt's rollout was removed")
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

// KIN-640: a project chat's sessions accumulate turn by turn, so only the newest few are kept, with their transcripts.
func TestResumeKeepsFewProjectChatSessions(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newResumeFixture(t)
		task := protocol.ProjectChatTask("P1")
		base := f.claudeBase(confined)
		if confined {
			base = filepath.Join(f.root, "P1", task, domain.AgentClaude)
		}
		var queries []app.SessionQuery
		var files []string
		for i := range 6 {
			dir := t.TempDir()
			id := "sess-" + string(rune('a'+i))
			file := filepath.Join(base, ClaudeProjectDir(dir), id+".jsonl")
			write(t, file, "{}")
			q := app.SessionQuery{Project: "P1", Task: task, Agent: domain.AgentClaude, Session: id, Workdir: dir, Dir: dir, Confined: confined}
			f.r.Remember(q)
			queries, files = append(queries, q), append(files, file)
		}
		next := t.TempDir()
		for i, q := range queries {
			q.Dir, q.Workdir = next, next
			kept := i >= len(queries)-maxProjectChatSessions
			if got := f.r.Resumable(q); got != kept {
				t.Fatalf("confined %v session %d: resumable %v", confined, i, got)
			}
			if _, err := os.Lstat(files[i]); (err == nil) != kept {
				t.Fatalf("confined %v session %d: transcript kept %v", confined, i, err == nil)
			}
		}
	}
}

// KIN-640: `claude --resume` keeps the session id, and every message of a project chat runs in a directory of its own,
// to which the whole transcript is copied. Only the newest turn's directory stays.
func TestResumeOfOneProjectChatSessionLeavesNoOldTranscripts(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newResumeFixture(t)
		task := protocol.ProjectChatTask("P1")
		base := f.claudeBase(confined)
		if confined {
			base = filepath.Join(f.root, "P1", task, domain.AgentClaude)
		}
		for i := range 10 {
			dir := t.TempDir()
			q := app.SessionQuery{Project: "P1", Task: task, Agent: domain.AgentClaude, Session: "sess-1", Dir: dir, Workdir: dir,
				Confined: confined}
			file := filepath.Join(base, ClaudeProjectDir(dir), "sess-1.jsonl")
			if i == 0 {
				write(t, file, "turn\n")
			} else if !f.r.Resumable(q) {
				t.Fatalf("confined %v turn %d: not resumable", confined, i)
			}
			f.r.Remember(q)
			if got := entries(t, base); len(got) > maxProjectChatSessions {
				t.Fatalf("confined %v turn %d: %d project directories", confined, i, len(got))
			}
			if !regularFile(file) {
				t.Fatalf("confined %v turn %d: the turn's transcript is gone", confined, i)
			}
		}
	}
}

// KIN-640: a Codex rollout of a project chat session that is no longer remembered goes from the task's store.
func TestResumeDropsOldProjectChatRollouts(t *testing.T) {
	t.Parallel()
	f := newResumeFixture(t)
	task := protocol.ProjectChatTask("P1")
	store := filepath.Join(f.root, "P1", task, domain.AgentCodex)
	var ids []string
	for i := range 6 {
		id := "0199a-" + string(rune('a'+i))
		state := t.TempDir()
		write(t, filepath.Join(state, CodexHomeDir, codexSessionsDir, "2026/12/24/rollout-x-"+id+".jsonl"),
			`{"type":"session_meta","payload":{"id":"`+id+`"}}`+"\n")
		f.r.Remember(app.SessionQuery{Project: "P1", Task: task, Agent: domain.AgentCodex, Session: id, Dir: state,
			Workdir: filepath.Join(state, "work")})
		ids = append(ids, id)
	}
	for i, id := range ids {
		if kept := i >= len(ids)-maxProjectChatSessions; (codexRollout(store, id) != "") != kept {
			t.Fatalf("session %d: rollout kept %v", i, !kept)
		}
	}
}
