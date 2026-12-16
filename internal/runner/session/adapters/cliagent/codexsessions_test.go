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

// base is where the task's Codex sessions are kept: the task's store in the sandbox, the operator's CODEX_HOME.
func (f codexSessionsFixture) base(confined bool) string {
	if confined {
		return filepath.Join(f.root, "P1", "T1", domain.AgentCodex)
	}
	return filepath.Join(f.codex, "sessions")
}

func rolloutAt(dir, day, id string) string {
	return filepath.Join(dir, day, "rollout-"+strings.ReplaceAll(day, "/", "-")+"T10-00-00-"+id+".jsonl")
}

// prepare builds a Codex run of task T in a new state directory and returns the state directory and its CODEX_HOME.
func (f codexSessionsFixture) prepare(t *testing.T, task, resume string, confined bool) (string, string) {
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
	return state, home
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
		base := f.base(confined)
		own := rolloutAt(base, "2026/12/15", "0199a-01")
		write(t, own, `{"own":1}`+"\n")
		other := rolloutAt(filepath.Join(f.root, "P1", "T2", domain.AgentCodex), "2026/12/15", "0199a-02")
		write(t, other, "{}\n")
		write(t, rolloutAt(f.base(false), "2026/12/14", "0199a-02"), "{}\n") // another task's, on the host
		write(t, rolloutAt(f.base(false), "2026/12/14", "0199a-03"), "{}\n") // the operator's own
		f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199a-01",
			Workdir: "/ws/a", Confined: confined})
		f.r.Remember(app.SessionQuery{Project: "P1", Task: "T2", Agent: domain.AgentCodex, Session: "0199a-02",
			Workdir: "/ws/b", Confined: confined})

		_, fresh := f.prepare(t, "T1", "", confined)
		if fi, err := os.Lstat(filepath.Join(fresh, "sessions")); err != nil || !fi.IsDir() {
			t.Fatalf("confined=%v: the sessions entry is not a directory of the attempt's own: %v", confined, err)
		}
		if got := sessionFiles(t, fresh); len(got) != 0 {
			t.Errorf("confined=%v: a fresh run sees %v", confined, got)
		}

		_, home := f.prepare(t, "T1", "0199a-01", confined)
		if got := sessionFiles(t, home); !slices.Equal(got, []string{filepath.Base(own)}) {
			t.Errorf("confined=%v: resuming the task's session the run sees %v", confined, got)
		}
		b, err := os.ReadFile(rolloutAt(filepath.Join(home, "sessions"), "2026/12/15", "0199a-01")) //nolint:gosec // test
		if err != nil || string(b) != `{"own":1}`+"\n" {
			t.Errorf("confined=%v: the copy %q %v", confined, b, err)
		}

		for _, id := range []string{"0199a-02", "0199a-03", "../x"} { // another task's, the operator's, a made-up one
			_, home := f.prepare(t, "T1", "", confined)
			if f.r.SeedCodex("P1", "T1", id, confined, home) {
				t.Errorf("confined=%v: session %s of another owner was copied", confined, id)
			}
			if got := sessionFiles(t, home); len(got) != 0 {
				t.Errorf("confined=%v: resuming %s the run sees %v", confined, id, got)
			}
		}
		// Recorded for the other kind of run: it lives where that kind keeps it.
		_, home = f.prepare(t, "T1", "", confined)
		if f.r.SeedCodex("P1", "T1", "0199a-01", !confined, home) {
			t.Errorf("confined=%v: a session of the other kind of run was copied", confined)
		}
	}
}

// AC (KIN-455): when an attempt ends its rollout goes back from its own CODEX_HOME to where the task's sessions are
// kept (replacing the older copy of a resumed session), so the next run resumes it and the usage reader finds it; a
// chat turn's rollout is never copied back; a symlink the agent left in either directory is not followed.
func TestCodexAttemptRolloutIsKeptForTheTask(t *testing.T) {
	t.Parallel()
	for _, confined := range []bool{false, true} {
		f := newCodexSessionsFixture(t)
		base := f.base(confined)
		if err := os.MkdirAll(base, 0o700); err != nil {
			t.Fatal(err)
		}
		state, home := f.prepare(t, "T1", "", confined)
		write(t, rolloutAt(filepath.Join(home, "sessions"), "2026/12/16", "0199b-01"), "first\n")
		write(t, filepath.Join(home, "sessions", "2026/12/16", "stray.jsonl"), "x\n")
		q := app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199b-01", Dir: state,
			Workdir: "/ws/a", Confined: confined}
		f.r.Remember(q)
		kept := rolloutAt(base, "2026/12/16", "0199b-01")
		if b, err := os.ReadFile(kept); err != nil || string(b) != "first\n" { //nolint:gosec // test
			t.Fatalf("confined=%v: the attempt's rollout was not kept: %q %v", confined, b, err)
		}
		if _, err := os.Lstat(filepath.Join(base, "2026/12/16", "stray.jsonl")); err == nil {
			t.Errorf("confined=%v: a file that is not the run's rollout was copied back", confined)
		}

		// The next attempt resumes it and appends: the task's copy is replaced.
		state2, home2 := f.prepare(t, "T1", "0199b-01", confined)
		resumed := rolloutAt(filepath.Join(home2, "sessions"), "2026/12/16", "0199b-01")
		write(t, resumed, "first\nsecond\n")
		q.Dir = state2
		f.r.Remember(q)
		if b, _ := os.ReadFile(kept); string(b) != "first\nsecond\n" { //nolint:gosec // test
			t.Errorf("confined=%v: the resumed rollout was not replaced: %q", confined, b)
		}

		// A chat turn's own rollout stays in its state directory.
		state3, home3 := f.prepare(t, "T1", "0199b-01", confined)
		write(t, rolloutAt(filepath.Join(home3, "sessions"), "2026/12/16", "0199b-09"), "turn\n")
		f.r.Forget(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199b-09", Dir: state3,
			Workdir: "/ws/turn", Confined: confined})
		if p := codexRollout(base, "0199b-09"); p != "" {
			t.Errorf("confined=%v: the chat turn's rollout reached the task's sessions: %s", confined, p)
		}

		// A rollout that is a symlink (to the operator's login, say) is not copied, nor one below a linked directory.
		secret := filepath.Join(t.TempDir(), "auth.json")
		write(t, secret, "token")
		state4, home4 := f.prepare(t, "T1", "", confined)
		link := rolloutAt(filepath.Join(home4, "sessions"), "2026/12/16", "0199b-04")
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, link); err != nil {
			t.Fatal(err)
		}
		q.Session, q.Dir = "0199b-04", state4
		f.r.Remember(q)
		if p := codexRollout(base, "0199b-04"); p != "" {
			t.Errorf("confined=%v: a linked rollout was copied: %s", confined, p)
		}
		// A dated directory in the task's sessions that links elsewhere is not written through.
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(base, "2025")); err != nil {
			t.Fatal(err)
		}
		state5, home5 := f.prepare(t, "T1", "", confined)
		write(t, rolloutAt(filepath.Join(home5, "sessions"), "2025/01/01", "0199b-05"), "x\n")
		q.Session, q.Dir = "0199b-05", state5
		f.r.Remember(q)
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

// AC (KIN-455): in the sandbox a copy back that would take the task's store over its quota is not made.
func TestCodexRolloutIsNotKeptOverTheStoresQuota(t *testing.T) {
	t.Parallel()
	f := newCodexSessionsFixture(t)
	f.r.Store.Limit = 10
	if err := os.MkdirAll(f.base(true), 0o700); err != nil {
		t.Fatal(err)
	}
	state, home := f.prepare(t, "T1", "", true)
	write(t, rolloutAt(filepath.Join(home, "sessions"), "2026/12/16", "0199c-01"), strings.Repeat("x", 64))
	f.r.Remember(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199c-01", Dir: state,
		Workdir: "/ws/a", Confined: true})
	if p := codexRollout(f.base(true), "0199c-01"); p != "" {
		t.Fatalf("copied past the quota: %s", p)
	}
	if f.r.Resumable(app.SessionQuery{Project: "P1", Task: "T1", Agent: domain.AgentCodex, Session: "0199c-01",
		Dir: t.TempDir(), Confined: true}) {
		t.Fatal("a session that was not kept is resumable")
	}
}
