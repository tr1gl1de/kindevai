package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/binary"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/release"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/statefiles"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/systemctl"
	selfupdate "github.com/tr1gl1de/kindevai/internal/runner/selfupdate/app"
	sudomain "github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

func TestSelfUpdateFlags(t *testing.T) {
	t.Parallel()
	if r := cli(t.Context(), t.TempDir(), "", nil, "run", "--self-update=system"); !errors.Is(r.err, domain.ErrNotEnrolled) {
		t.Fatalf("--self-update=system: %v (want the not-enrolled error: the flag parsed)", r.err)
	}
	if r := cli(t.Context(), t.TempDir(), "", nil, "run", "--self-update=root"); !errors.Is(r.err, sudomain.ErrMode) {
		t.Fatalf("--self-update=root: %v", r.err)
	}
	if err := checkSelfUpdateMode("user", "darwin"); err == nil {
		t.Fatal("self-update on macOS passed")
	}
	if r := cli(t.Context(), t.TempDir(), "", nil, "self-update"); r.err == nil || !strings.Contains(r.err.Error(), "--state-dir") {
		t.Fatalf("self-update without --state-dir: %v", r.err)
	}
	// KIN-259: the wait for the new agent stays within 10 minutes (inside the unit's TimeoutStartSec).
	if r := cli(t.Context(), t.TempDir(), "", nil, "self-update", "--state-dir", t.TempDir(), "--timeout", "11m"); r.err == nil ||
		!strings.Contains(r.err.Error(), "--timeout") {
		t.Fatalf("--timeout 11m: %v", r.err)
	}
	if got := defaultUpdateStateDir(sudomain.ModeUser, "/home/u", ""); got != "/home/u/.local/state/kindevai-runner-update" {
		t.Fatalf("user state dir %s", got)
	}
	if got := defaultUpdateStateDir(sudomain.ModeUser, "/home/u", "/x"); got != "/x/kindevai-runner-update" {
		t.Fatalf("user state dir %s", got)
	}
	if got := oldUpdateStateDir(sudomain.ModeUser, "/home/u", ""); got != "/home/u/.config/kindevai-runner-update" {
		t.Errorf("user, systemd before 254: %s", got)
	}
	if got := oldUpdateStateDir(sudomain.ModeUser, "/home/u", "/c"); got != "/c/kindevai-runner-update" {
		t.Errorf("user, systemd before 254, XDG_CONFIG_HOME: %s", got)
	}
	if got := oldUpdateStateDir(sudomain.ModeSystem, "/home/u", "/c"); got != "" {
		t.Errorf("system: %s", got)
	}
	if got := defaultUpdateStateDir(sudomain.ModeSystem, "/home/u", "/x"); got != systemUpdateState {
		t.Fatalf("system state dir %s", got)
	}
}

func TestSelfUpdateCommandRouted(t *testing.T) {
	t.Parallel()
	a, err := selfUpdateAgent("system", "", t.TempDir(), "linux", nil)
	if err != nil || a == nil {
		t.Fatalf("agent %v %v", a, err)
	}
	var next []string
	h := withSelfUpdate(a, func(_ context.Context, c protocol.Command) error { next = append(next, c.Kind); return nil })
	_ = h(t.Context(), protocol.Command{Kind: protocol.CommandMirrorsPrune})
	_ = h(t.Context(), protocol.Command{Kind: protocol.CommandAgentUpdate, Body: []byte(`{}`)})
	if len(next) != 1 || next[0] != protocol.CommandMirrorsPrune {
		t.Fatalf("passed on %v", next)
	}
	if off, err := selfUpdateAgent("", "", t.TempDir(), "linux", nil); off != nil || err != nil {
		t.Fatal("off by default")
	}
}

// end-to-end over the real adapters: a TLS release server, the binary in a temp dir, systemctl faked.
type e2e struct {
	dir, data, state, exe string
	srv                   *httptest.Server
	archive               []byte
	sums                  string
	calls                 []string
	// connects: the restarted daemon authorizes as this version (empty: it never connects).
	connects string
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	x := &e2e{dir: t.TempDir(), data: t.TempDir(), state: t.TempDir()}
	x.exe = filepath.Join(x.dir, "ai-runner")
	if err := os.WriteFile(x.exe, []byte("old binary"), 0o755); err != nil { //nolint:gosec // test executable
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "ai-runner", Typeflag: tar.TypeReg, Mode: 0o755, Size: 10})
	_, _ = tw.Write([]byte("new binary"))
	_ = tw.Close()
	_ = gz.Close()
	x.archive = buf.Bytes()
	sum := sha256.Sum256(x.archive)
	x.sums = hex.EncodeToString(sum[:]) + "  kindevai-runner_1.5.0_linux_amd64.tar.gz\n"
	x.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl/v1.5.0/SHA256SUMS":
			_, _ = w.Write([]byte(x.sums))
		case "/dl/v1.5.0/kindevai-runner_1.5.0_linux_amd64.tar.gz":
			_, _ = w.Write(x.archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(x.srv.Close)
	x.connects = "1.5.0"
	return x
}

func (x *e2e) run(t *testing.T) *protocol.AgentUpdateResult {
	t.Helper()
	files := statefiles.Files{DataDir: x.data, StateDir: x.state}
	if err := files.SaveRequest(protocol.AgentUpdate{RequestID: "r1", Version: "1.5.0"}); err != nil {
		t.Fatal(err)
	}
	rel, err := release.New(x.srv.URL+"/dl/", x.srv.Client().Transport.(*http.Transport).Clone())
	if err != nil {
		t.Fatal(err)
	}
	units := systemctl.Systemctl{Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		x.calls = append(x.calls, strings.Join(args, " "))
		if args[0] == "restart" && x.connects != "" {
			b, _ := os.ReadFile(x.exe) //nolint:gosec // test path
			if string(b) == "new binary" {
				_ = files.WriteStatus(sudomain.AgentStatus{Version: x.connects, AuthorizedAt: time.Now()})
			}
		}
		return nil, nil
	}}
	bin := binary.Binary{Exe: x.exe, TempDir: x.state, Run: func(_ context.Context, p string, _ ...string) ([]byte, error) {
		b, err := os.ReadFile(p) //nolint:gosec // test path
		if err != nil || string(b) != "new binary" {
			return nil, errors.New("not the staged binary")
		}
		return []byte("ai-runner 1.5.0 linux/amd64\n"), nil
	}}
	u := &selfupdate.Updater{Version: "1.4.0", GOOS: "linux", GOARCH: "amd64", Releases: rel, Binary: bin, Units: units,
		Files: files, Timeout: 300 * time.Millisecond, Every: 20 * time.Millisecond}
	res, err := u.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stored, err := files.Result()
	if err != nil || stored == nil || *stored != *res {
		t.Fatalf("stored result %+v, %v", stored, err)
	}
	return res
}

func (x *e2e) binary(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(x.exe) //nolint:gosec // test path
	return string(b)
}

// KIN-232 AC: verified download, atomic swap with ai-runner.prev kept, restart, confirmed by the new agent's connect.
func TestSelfUpdateEndToEnd(t *testing.T) {
	t.Parallel()
	x := newE2E(t)
	res := x.run(t)
	if res.Status != protocol.UpdateUpdated || x.binary(t) != "new binary" {
		t.Fatalf("result %+v, binary %q", res, x.binary(t))
	}
	if prev, _ := os.ReadFile(x.exe + ".prev"); string(prev) != "old binary" { //nolint:gosec // test path
		t.Fatalf("prev %q", prev)
	}
	if strings.Join(x.calls, ";") != "restart kindevai-runner" {
		t.Fatalf("systemctl %v", x.calls)
	}
}

// KIN-232 AC: the new agent never connects → the previous binary is restored and restarted, reported rolled_back.
func TestSelfUpdateRollsBackEndToEnd(t *testing.T) {
	t.Parallel()
	x := newE2E(t)
	x.connects = ""
	res := x.run(t)
	if res.Status != protocol.UpdateRolledBack || x.binary(t) != "old binary" {
		t.Fatalf("result %+v, binary %q", res, x.binary(t))
	}
	if strings.Join(x.calls, ";") != "restart kindevai-runner;restart kindevai-runner" {
		t.Fatalf("systemctl %v", x.calls)
	}
}

// KIN-232 AC: a download that does not match SHA256SUMS is never installed.
func TestSelfUpdateChecksumMismatchEndToEnd(t *testing.T) {
	t.Parallel()
	x := newE2E(t)
	x.sums = strings.Repeat("0", 64) + "  kindevai-runner_1.5.0_linux_amd64.tar.gz\n"
	res := x.run(t)
	if res.Status != protocol.UpdateFailed || !strings.Contains(res.Error, "checksum") || x.binary(t) != "old binary" {
		t.Fatalf("result %+v, binary %q", res, x.binary(t))
	}
	if _, err := os.Stat(x.exe + ".new"); err == nil {
		t.Fatal("a staged binary was left behind")
	}
	if len(x.calls) != 0 { // KIN-257: the daemon reports it without a restart

		t.Fatalf("systemctl %v", x.calls)
	}
}

// KIN-232: the runner units opt in with a single-token flag (install.sh merges it into existing units), and the update
// units run `ai-runner self-update` once, on demand, with the paths the runner derives.
func TestSelfUpdateTemplates(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "runner", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if s := read("kindevai-runner.service"); !strings.Contains(s, " --self-update=system\n") {
		t.Error("the system unit does not opt in")
	}
	if s := read("kindevai-runner-user.service"); !strings.Contains(s, " --self-update=user\n") {
		t.Error("the user unit does not opt in")
	}
	for name, want := range map[string][]string{
		"kindevai-runner-update.service": {"ExecStart=/usr/local/bin/ai-runner self-update --data-dir /var/lib/kindevai-runner " +
			"--state-dir " + systemUpdateState + " --unit kindevai-runner\n", "StateDirectory=kindevai-runner-update\n"},
		"kindevai-runner-update-user.service": {"ExecStart=%h/.local/bin/ai-runner self-update --data-dir " +
			"%h/.local/share/kindevai-runner --state-dir %S/kindevai-runner-update --unit kindevai-runner --user\n"},
	} {
		s := read(name)
		for _, w := range append(want, "Type=oneshot\n", "NoNewPrivileges=yes\n") {
			if !strings.Contains(s, w) {
				t.Errorf("%s lacks %q", name, w)
			}
		}
		if strings.Contains(s, "[Install]") {
			t.Errorf("%s must not be enabled: it runs on demand only", name)
		}
	}
}
