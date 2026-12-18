//go:build unix

package cliagent

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// codexSessionsFixture: a Resume over a task store and an operator CODEX_HOME, and Agents with a Codex adapter that
// copies resumed sessions through it.
type codexSessionsFixture struct {
	resumeFixture
	g       *Agents
	workdir string
}

func newCodexSessionsFixture(t *testing.T) codexSessionsFixture {
	t.Helper()
	f := codexSessionsFixture{resumeFixture: newResumeFixture(t), workdir: t.TempDir()}
	bin, err := filepath.Abs("testdata/fakecli.sh")
	if err != nil {
		t.Fatal(err)
	}
	a := f.r.Agents.Adapters[domain.AgentCodex]
	a.Config.Binary, a.Config.Path = bin, "/usr/bin:/bin"
	a.Config.Env = append(a.Config.Env, "OPENAI_API_KEY=sk-test") // a login the sandbox can use
	f.g = f.r.Agents
	f.g.Sessions = f.r
	return f
}

// base is the task's store, where its Codex sessions are kept on the host and in the sandbox (KIN-455).
func (f codexSessionsFixture) base(task string) string {
	return filepath.Join(f.root, "P1", task, domain.AgentCodex)
}

// operatorSessions is the operator's own Codex sessions directory.
func (f codexSessionsFixture) operatorSessions() string { return filepath.Join(f.codex, "sessions") }

func rolloutAt(dir, day, id string) string {
	return filepath.Join(dir, day, "rollout-"+strings.ReplaceAll(day, "/", "-")+"T10-00-00-"+id+".jsonl")
}

// meta is a rollout's first line as Codex writes it, for session id, plus body.
func meta(id, body string) string {
	return `{"timestamp":"2026-12-16T10:00:00Z","type":"session_meta","payload":{"id":"` + id + `","cwd":"/ws"}}` + "\n" + body
}

// prepare builds a Codex run of task in a new state directory and returns the state directory, its CODEX_HOME and
// the command.
func (f codexSessionsFixture) prepare(t *testing.T, task, resume string, confined bool) (string, string, app.AgentCommand) {
	t.Helper()
	state := t.TempDir()
	cmd, err := f.g.Prepare(state, domain.AgentRequest{Agent: domain.AgentCodex, Workdir: f.workdir, Resume: resume,
		Project: "P1", Task: task, Confined: confined, Timeout: 60e9}, "p", domain.PermissionsReadOnly)
	if err != nil {
		t.Fatal(err)
	}
	home := envValue(cmd.Env, "CODEX_HOME")
	if home != filepath.Join(state, CodexHomeDir) {
		t.Fatalf("CODEX_HOME = %q", home)
	}
	return state, home, cmd
}

// attempt runs an attempt of task that resumes resume (or starts a session) and writes content as the rollout of
// session id on day, then ends; it returns the state directory.
func (f codexSessionsFixture) attempt(t *testing.T, task, resume, id, day, content string, confined bool) string {
	t.Helper()
	state, home, _ := f.prepare(t, task, resume, confined)
	write(t, rolloutAt(filepath.Join(home, "sessions"), day, id), content)
	f.r.Remember(app.SessionQuery{Project: "P1", Task: task, Agent: domain.AgentCodex, Session: id, Dir: state,
		Workdir: "/ws/" + task, Confined: confined})
	return state
}

func (f codexSessionsFixture) resumable(task, id string, confined bool) bool {
	return f.r.Resumable(app.SessionQuery{Project: "P1", Task: task, Agent: domain.AgentCodex, Session: id,
		Dir: "/state/turn", Confined: confined})
}

// sessionFiles lists every file and symlink reachable below the CODEX_HOME's sessions directory, following links (as
// the agent would).
func sessionFiles(t *testing.T, home string) []string {
	t.Helper()
	var out []string
	var walk func(dir string)
	walk = func(dir string) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			p := filepath.Join(dir, e.Name())
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				walk(p)
				continue
			}
			out = append(out, e.Name())
		}
	}
	walk(filepath.Join(home, "sessions"))
	return out
}

// AC (KIN-455): the attempt's CODEX_HOME exposes only the sessions of its task, on the host and confined: its sessions
// directory is its own (no link to the operator's), and a resumed run gets a copy of just the session it resumes, only
// when an attempt of the same task ran it. Another task's rollout and the operator's own are not readable through it.
func TestCodexAttemptHomeExposesOnlyTheTasksSessions(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newCodexSessionsFixture(t)
		f.attempt(t, "T1", "", "0199a-01", "2026/12/15", meta("0199a-01", "own\n"), confined)
		f.attempt(t, "T2", "", "0199a-02", "2026/12/15", meta("0199a-02", ""), confined)
		write(t, rolloutAt(f.operatorSessions(), "2026/12/14", "0199a-03"), meta("0199a-03", "")) // the operator's own

		_, fresh, _ := f.prepare(t, "T1", "", confined)
		if fi, err := os.Lstat(filepath.Join(fresh, "sessions")); err != nil || !fi.IsDir() {
			t.Fatalf("confined=%v: the sessions entry is not a directory of the attempt's own: %v", confined, err)
		}
		if got := sessionFiles(t, fresh); len(got) != 0 {
			t.Errorf("confined=%v: a fresh run sees %v", confined, got)
		}

		_, home, cmd := f.prepare(t, "T1", "0199a-01", confined)
		if got := sessionFiles(t, home); len(got) != 1 || !strings.Contains(got[0], "0199a-01") || cmd.ResumeMissed {
			t.Errorf("confined=%v: resuming the task's session the run sees %v (missed %v)", confined, got, cmd.ResumeMissed)
		}
		b, err := os.ReadFile(rolloutAt(filepath.Join(home, "sessions"), "2026/12/15", "0199a-01")) //nolint:gosec // test
		if err != nil || string(b) != meta("0199a-01", "own\n") {
			t.Errorf("confined=%v: the copy %q %v", confined, b, err)
		}

		for _, id := range []string{"0199a-02", "0199a-03", "../x"} { // another task's, the operator's, a made-up one
			_, home, _ := f.prepare(t, "T1", "", confined)
			if f.r.SeedCodex("P1", "T1", id, confined, home) {
				t.Errorf("confined=%v: session %s of another owner was copied", confined, id)
			}
			if got := sessionFiles(t, home); len(got) != 0 {
				t.Errorf("confined=%v: resuming %s the run sees %v", confined, id, got)
			}
		}
		// Recorded for the other kind of run: not copied.
		_, home, _ = f.prepare(t, "T1", "", confined)
		if f.r.SeedCodex("P1", "T1", "0199a-01", !confined, home) {
			t.Errorf("confined=%v: a session of the other kind of run was copied", confined)
		}
	}
}

// AC (KIN-455): a Codex resume never fails for a session the runner does not keep for the task — one from before the
// upgrade (in the operator's sessions, recorded or not), another task's, one whose copy back failed: the run starts a
// fresh session (no `resume` on its command line), the prompt says so, and the attempt reports the miss.
func TestCodexResumeOfAnUnkeptSessionRunsFresh(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newCodexSessionsFixture(t)
		// Before the upgrade: the attempt's rollout went to the operator's sessions and the index has it.
		write(t, rolloutAt(f.operatorSessions(), "2026/12/10", "0199d-01"), meta("0199d-01", ""))
		f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199d-01",
			Workdir: "/ws/T1", Confined: confined})
		// A copy back that failed: the rollout claims another session.
		f.attempt(t, "T1", "", "0199d-02", "2026/12/16", meta("0199d-99", ""), confined)
		f.attempt(t, "T2", "", "0199d-03", "2026/12/16", meta("0199d-03", ""), confined)
		for _, id := range []string{"0199d-01", "0199d-02", "0199d-03"} {
			_, _, cmd := f.prepare(t, "T1", id, confined)
			if !cmd.ResumeMissed || slices.Contains(cmd.Args, "resume") || slices.Contains(cmd.Args, id) {
				t.Errorf("confined=%v %s: missed %v args %q", confined, id, cmd.ResumeMissed, cmd.Args)
			}
			b, err := os.ReadFile(cmd.PromptFile)
			if err != nil || !strings.HasPrefix(string(b), "p") || !strings.HasSuffix(string(b), app.ChatFreshNote) {
				t.Errorf("confined=%v %s: prompt %q %v", confined, id, b, err)
			}
		}
		_, _, cmd := f.prepare(t, "T2", "0199d-03", confined) // its own task: resumed
		if cmd.ResumeMissed || !slices.Contains(cmd.Args, "0199d-03") {
			t.Errorf("confined=%v: the task's own session was not resumed: %q", confined, cmd.Args)
		}
	}
}

// AC (KIN-455): when an attempt ends its rollout goes from its own CODEX_HOME into the task's store — on the host too,
// never into the operator's sessions — replacing the older copy of a resumed session, so the next run resumes it. Not
// kept, and its record dropped: a chat turn's rollout, a file that is not the run's rollout (another name, a
// session_meta of another session), a symlink; a dated directory of the store that links elsewhere is not written
// through, and temporary copies an interrupted copy left are swept.
func TestCodexAttemptRolloutIsKeptInTheTasksStore(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newCodexSessionsFixture(t)
		base := f.base("T1")
		state := f.attempt(t, "T1", "", "0199b-01", "2026/12/16", meta("0199b-01", "first\n"), confined)
		write(t, filepath.Join(state, CodexHomeDir, "sessions", "2026/12/16", "stray.jsonl"), "x\n")
		kept := rolloutAt(base, "2026/12/16", "0199b-01")
		if b, err := os.ReadFile(kept); err != nil || string(b) != meta("0199b-01", "first\n") { //nolint:gosec // test
			t.Fatalf("confined=%v: the attempt's rollout was not kept: %q %v", confined, b, err)
		}
		if _, err := os.Stat(f.operatorSessions()); err == nil {
			t.Errorf("confined=%v: the operator's sessions were written", confined)
		}
		if !f.resumable("T1", "0199b-01", confined) {
			t.Errorf("confined=%v: the kept session is not resumable", confined)
		}

		// The next attempt resumes it and appends: the task's copy is replaced; a stale temporary copy goes.
		write(t, filepath.Join(base, "2026/12/16", ".copy-left-over"), "x")
		f.attempt(t, "T1", "0199b-01", "0199b-01", "2026/12/16", meta("0199b-01", "first\nsecond\n"), confined)
		if b, _ := os.ReadFile(kept); string(b) != meta("0199b-01", "first\nsecond\n") { //nolint:gosec // test
			t.Errorf("confined=%v: the resumed rollout was not replaced: %q", confined, b)
		}
		if got := entries(t, filepath.Join(base, "2026/12/16")); !slices.Equal(got, []string{filepath.Base(kept)}) {
			t.Errorf("confined=%v: the store's day holds %v", confined, got)
		}

		// A chat turn's own rollout stays in its state directory.
		_, home, _ := f.prepare(t, "T1", "0199b-01", confined)
		write(t, rolloutAt(filepath.Join(home, "sessions"), "2026/12/16", "0199b-09"), meta("0199b-09", ""))
		f.r.Forget(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199b-09",
			Workdir: "/ws/turn", Confined: confined})
		if p := codexRollout(base, "0199b-09"); p != "" {
			t.Errorf("confined=%v: the chat turn's rollout reached the task's sessions: %s", confined, p)
		}

		// The same session again, but its rollout now claims another session: not kept, its record dropped.
		f.attempt(t, "T1", "0199b-01", "0199b-01", "2026/12/16", meta("0199b-77", "planted\n"), confined)
		if b, _ := os.ReadFile(kept); string(b) != meta("0199b-01", "first\nsecond\n") { //nolint:gosec // test
			t.Errorf("confined=%v: a rollout of another session replaced the kept one: %q", confined, b)
		}
		if f.resumable("T1", "0199b-01", confined) {
			t.Errorf("confined=%v: a session whose copy back failed is still recorded", confined)
		}

		// A rollout that is a symlink (to the operator's login, say) is not kept.
		secret := filepath.Join(t.TempDir(), "auth.json")
		write(t, secret, meta("0199b-04", ""))
		_, home, _ = f.prepare(t, "T1", "", confined)
		link := rolloutAt(filepath.Join(home, "sessions"), "2026/12/16", "0199b-04")
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, link); err != nil {
			t.Fatal(err)
		}
		f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199b-04",
			Dir: filepath.Dir(home), Workdir: "/ws/T1", Confined: confined})
		if p := codexRollout(base, "0199b-04"); p != "" || f.resumable("T1", "0199b-04", confined) {
			t.Errorf("confined=%v: a linked rollout was kept: %s", confined, p)
		}

		// A dated directory in the store that links elsewhere is not written through.
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(base, "2025")); err != nil {
			t.Fatal(err)
		}
		f.attempt(t, "T1", "", "0199b-05", "2025/01/01", meta("0199b-05", ""), confined)
		if err := filepath.WalkDir(outside, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				t.Errorf("confined=%v: written through a link: %s", confined, p)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// AC (KIN-455): a copy back that would take the task's store over its quota is not made; the size of the rollout it
// replaces counts back.
func TestCodexRolloutIsKeptWithinTheStoresQuota(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newCodexSessionsFixture(t)
		first := meta("0199c-01", strings.Repeat("x", 600))
		f.r.Store.Limit = int64(len(first)) + 300
		f.attempt(t, "T1", "", "0199c-01", "2026/12/16", first, confined)
		if !f.resumable("T1", "0199c-01", confined) {
			t.Fatalf("confined=%v: the first rollout was not kept", confined)
		}
		grown := first + strings.Repeat("y", 200) // fits only once the older copy's size counts back
		f.attempt(t, "T1", "0199c-01", "0199c-01", "2026/12/16", grown, confined)
		if b, _ := os.ReadFile(rolloutAt(f.base("T1"), "2026/12/16", "0199c-01")); string(b) != grown { //nolint:gosec // test
			t.Errorf("confined=%v: the grown rollout was not kept (%d bytes)", confined, len(b))
		}
		f.attempt(t, "T1", "", "0199c-02", "2026/12/16", meta("0199c-02", strings.Repeat("z", 400)), confined)
		if p := codexRollout(f.base("T1"), "0199c-02"); p != "" || f.resumable("T1", "0199c-02", confined) {
			t.Errorf("confined=%v: copied past the quota: %s", confined, p)
		}
	}
}
