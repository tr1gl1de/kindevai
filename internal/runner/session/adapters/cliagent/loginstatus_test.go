//go:build unix

package cliagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// statusFixture is a CLI home whose fake claude and codex (testdata/status) are "installed".
type statusFixture struct {
	t    *testing.T
	home string
	s    *LoginStatus
}

func newStatusFixture(t *testing.T, installed ...string) *statusFixture {
	t.Helper()
	f := &statusFixture{t: t, home: t.TempDir()}
	f.s = &LoginStatus{Home: f.home, Layout: protocol.LayoutUser, GOOS: "linux", LookPath: func(name string) (string, error) {
		for _, n := range installed {
			if n == name {
				return filepath.Abs(filepath.Join("testdata", "status", name))
			}
		}
		return "", errors.New("not found")
	}}
	return f
}

func (f *statusFixture) write(rel, content string) {
	f.t.Helper()
	p := filepath.Join(f.home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *statusFixture) calls() string {
	b, _ := os.ReadFile(filepath.Join(f.home, "calls"))
	return string(b)
}

// inspect returns the states by CLI name, checked against the wire contract.
func (f *statusFixture) inspect() map[string]protocol.CLIState {
	f.t.Helper()
	st := f.s.Inspect(f.t.Context())
	if err := st.Validate(); err != nil {
		f.t.Fatal(err)
	}
	b, _ := json.Marshal(st)
	for _, leak := range []string{"someone", "sk-", f.home} {
		if strings.Contains(string(b), leak) {
			f.t.Fatalf("the status carries %q: %s", leak, b)
		}
	}
	out := map[string]protocol.CLIState{}
	for _, c := range st.CLIs {
		out[c.Name] = c
	}
	if len(out) != 2 {
		f.t.Fatalf("status %s", b)
	}
	return out
}

const (
	claudeLogin = ".claude/.credentials.json"
	codexLogin  = ".codex/auth.json"
)

func TestLoginStatusOfEachCLI(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		cli, goos, version, exit string
		login                    string // the login file to write
		want                     string
	}{
		"claude signed in":                      {cli: "claude", exit: "0", login: claudeLogin, want: protocol.LoginSignedIn},
		"claude signed out":                     {cli: "claude", exit: "1", want: protocol.LoginSignedOut},
		"claude file left after a logout":       {cli: "claude", exit: "1", login: claudeLogin, want: protocol.LoginSignedOut},
		"claude unclear answer":                 {cli: "claude", exit: "7", login: claudeLogin, want: protocol.LoginUnknown},
		"claude login the sandbox lacks":        {cli: "claude", exit: "0", want: protocol.LoginUnknown},
		"claude login in the macOS keychain":    {cli: "claude", goos: "darwin", exit: "0", want: protocol.LoginSignedIn},
		"old claude with a login file":          {cli: "claude", version: "2.1.40", exit: "1", login: claudeLogin, want: protocol.LoginSignedIn},
		"old claude without one":                {cli: "claude", version: "2.1.40", exit: "0", want: protocol.LoginSignedOut},
		"old claude without one on macOS":       {cli: "claude", goos: "darwin", version: "2.1.40", exit: "0", want: protocol.LoginUnknown},
		"claude of an unreadable version":       {cli: "claude", version: "nightly", exit: "0", login: claudeLogin, want: protocol.LoginSignedIn},
		"codex signed in":                       {cli: "codex", exit: "0", login: codexLogin, want: protocol.LoginSignedIn},
		"codex signed out":                      {cli: "codex", exit: "1", want: protocol.LoginSignedOut},
		"codex before login status":             {cli: "codex", version: "0.10.0", exit: "1", login: codexLogin, want: protocol.LoginSignedIn},
		"codex unclear answer (usage error: 2)": {cli: "codex", exit: "2", want: protocol.LoginUnknown},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newStatusFixture(t, c.cli)
			if c.goos != "" {
				f.s.GOOS = c.goos
			}
			if c.version != "" {
				f.write(c.cli+".version", c.version)
			}
			f.write(c.cli+".exit", c.exit)
			if c.login != "" {
				f.write(c.login, "{}")
			}
			got := f.inspect()
			if s := got[c.cli]; !s.Installed || s.Version == "" || s.Login != c.want {
				t.Fatalf("%+v, want %s", s, c.want)
			}
			// A version without the status command is never asked: it could take the words for a prompt.
			asked := strings.Contains(f.calls(), "status")
			if old := c.version != ""; asked == old {
				t.Fatalf("calls %q", f.calls())
			}
			for n, s := range got {
				if n != c.cli && (s.Installed || s.Version != "" || s.Login != protocol.LoginUnknown) {
					t.Fatalf("missing CLI: %+v", s)
				}
			}
		})
	}
}

// The token stored by `ai-runner cli-login claude` counts until it expires. It is judged by the file's metadata alone:
// neither this process nor the CLI it asks gets the token.
func TestLoginStatusWithTheRunnersClaudeToken(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "claude")
	f.write("claude.exit", "1") // what the CLI says without the token
	if err := SaveClaudeToken(f.home, testToken, time.Now()); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(f.home, ClaudeTokenFile)
	if err := os.WriteFile(token, []byte("unreadable content"), 0o600); err != nil { // the content plays no part
		t.Fatal(err)
	}
	if s := f.inspect()["claude"]; s.Login != protocol.LoginSignedIn {
		t.Fatalf("%+v", s)
	}
	if strings.Contains(f.calls(), "TOKEN") {
		t.Fatalf("the CLI got the token: %q", f.calls())
	}
	if err := os.Chmod(token, 0o644); err != nil { //nolint:gosec // G302: a token others can read is never used
		t.Fatal(err)
	}
	if s := f.inspect()["claude"]; s.Login != protocol.LoginSignedOut {
		t.Fatalf("token others can read: %+v", s)
	}
	old := time.Now().Add(-ClaudeTokenLifetime - time.Hour)
	if err := errors.Join(os.Chmod(token, 0o600), os.Chtimes(token, old, old)); err != nil {
		t.Fatal(err)
	}
	if s := f.inspect()["claude"]; s.Login != protocol.LoginSignedOut {
		t.Fatalf("expired token: %+v", s)
	}
}

// A CLI that hangs costs its timeout, not the runner: unknown.
func TestLoginStatusTimesOut(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "codex")
	f.write(codexLogin, "{}")
	f.inspect() // fills the version cache, so the short timeout below covers the status command only
	f.write("codex.exit", "hang")
	f.s.Timeout = 50 * time.Millisecond
	if s := f.inspect()["codex"]; s.Login != protocol.LoginUnknown || !s.Installed {
		t.Fatalf("%+v", s)
	}
}

// A CLI that does not even print its version is installed, and nothing more is claimed.
func TestLoginStatusOfABrokenCLI(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t)
	f.write(claudeLogin, "{}")
	f.s.LookPath = func(string) (string, error) { return filepath.Abs("testdata/status") } // a directory: cannot run
	if s := f.inspect()["claude"]; !s.Installed || s.Version != "" || s.Login != protocol.LoginUnknown {
		t.Fatalf("%+v", s)
	}
}

// Checks are cheap: the version is asked once per binary, and the fingerprint (no process started) changes when a
// login or a CLI appears.
func TestLoginStatusCachesTheVersionAndFingerprintsLogins(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t, "claude")
	before := f.s.Fingerprint()
	if f.calls() != "" {
		t.Fatalf("the fingerprint ran %q", f.calls())
	}
	f.inspect()
	f.inspect()
	if n := strings.Count(f.calls(), "--version"); n != 1 {
		t.Fatalf("version asked %d times", n)
	}
	if f.s.Fingerprint() != before {
		t.Fatal("the fingerprint changed by itself")
	}
	f.write(claudeLogin, "{}")
	in := f.s.Fingerprint()
	f.write(codexLogin, "{}")
	if in == before || f.s.Fingerprint() == in {
		t.Fatal("a new login did not change the fingerprint")
	}
	both := newStatusFixture(t, "claude", "codex")
	both.s.Home = f.home
	if both.s.Fingerprint() == f.s.Fingerprint() {
		t.Fatal("an installed CLI did not change the fingerprint")
	}
}

// KIN-285: a CLI installed only where the service's PATH does not reach (nvm, ~/.local/bin) is reported as such, found
// within a poll by its fingerprint, and never run.
func TestLoginStatusReportsACLIOutsideThePath(t *testing.T) {
	t.Parallel()
	f := newStatusFixture(t)
	f.s.UserBins = UserBinDirs(f.home, f.home, "")[3:] // without the machine-wide directories
	before := f.s.Fingerprint()
	const at = ".nvm/versions/node/v22.1.0/bin/claude"
	f.write(at, "#!/bin/sh\ntouch \"$0.ran\"\n")
	if s := f.inspect()["claude"]; s.OutsidePath {
		t.Fatalf("a file that cannot run: %+v", s)
	}
	bin := filepath.Join(f.home, at)
	if err := os.Chmod(bin, 0o700); err != nil { //nolint:gosec // G302: a fake CLI
		t.Fatal(err)
	}
	if f.s.Fingerprint() == before {
		t.Fatal("the fingerprint did not change")
	}
	got := f.inspect()
	if s := got["claude"]; s.Installed || !s.OutsidePath || s.Version != "" {
		t.Fatalf("%+v", s)
	}
	if got["codex"].OutsidePath {
		t.Fatal("codex is nowhere")
	}
	if b := f.s.Binaries()["claude"]; b.Path != "" || b.Outside != bin {
		t.Fatalf("binary %+v", b)
	}
	if _, err := os.Stat(bin + ".ran"); err == nil {
		t.Fatal("a CLI outside the PATH was run")
	}
}
