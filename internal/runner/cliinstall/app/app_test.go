package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/statefile"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/app"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

type fake struct {
	mu        sync.Mutex
	calls     []string
	latest    protocol.Version
	installed map[string]protocol.Version
	foreign   string
	fail      map[string]error
	hold      chan struct{} // a download waits for it
}

func (f *fake) step(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return f.fail[s]
}

func (f *fake) all() string { f.mu.Lock(); defer f.mu.Unlock(); return strings.Join(f.calls, " ") }

func (f *fake) Latest(context.Context, domain.Spec) (protocol.Version, error) {
	return f.latest, f.step("latest")
}

func (f *fake) Download(ctx context.Context, p domain.Package, w io.Writer, progress func(int)) error {
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	progress(50)
	_, _ = io.WriteString(w, p.Name)
	return f.step("download")
}

type staging struct {
	*fake
	bytes.Buffer
}

func (s *staging) Unpack(context.Context, domain.Package) error { return s.step("unpack") }
func (s *staging) Check(context.Context, domain.Package) error  { return s.step("check") }
func (s *staging) Close()                                       { _ = s.step("close") }
func (s *staging) Activate(p domain.Package) error {
	if err := s.step("activate"); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.installed[p.CLI] = p.Release
	return nil
}

func newFake() *fake {
	return &fake{latest: protocol.Version{Major: 2, Minor: 1, Patch: 400}, installed: map[string]protocol.Version{}, fail: map[string]error{}}
}

func (f *fake) installer() *app.Installer {
	return &app.Installer{Source: func() (app.Source, error) { return f, f.step("source") },
		Begin: func() (app.Staging, error) { return &staging{fake: f}, f.step("begin") },
		Release: func(cli string) (protocol.Version, bool) {
			f.mu.Lock()
			defer f.mu.Unlock()
			v, ok := f.installed[cli]
			return v, ok
		},
		Foreign: func(string) string { return f.foreign }, Platform: domain.Platform{OS: "linux", Arch: "amd64"}}
}

func noProgress(string, int, protocol.Version) {}

func TestInstallSteps(t *testing.T) {
	t.Parallel()
	f := newFake()
	v, err := f.installer().Install(t.Context(), "claude", noProgress)
	if err != nil || v != f.latest || f.all() != "source latest begin download unpack check activate close" {
		t.Fatalf("%v, %v: %s", v, err, f.all())
	}
	// Again: the release is current, nothing is downloaded.
	f.calls = nil
	if _, err := f.installer().Install(t.Context(), "claude", noProgress); err != nil || f.all() != "source latest" {
		t.Fatalf("%v: %s", err, f.all())
	}
	// A newer one updates the runner's own installation; an older one does not.
	f.calls, f.latest = nil, protocol.Version{Major: 2, Minor: 1, Patch: 401}
	if _, err := f.installer().Install(t.Context(), "claude", noProgress); err != nil || f.installed["claude"] != f.latest {
		t.Fatalf("%v: %v", err, f.installed)
	}
	f.calls, f.latest = nil, protocol.Version{Major: 2, Minor: 1, Patch: 350}
	if v, err := f.installer().Install(t.Context(), "claude", noProgress); err != nil || v.Patch != 401 || f.all() != "source latest" {
		t.Fatalf("%v, %v: %s", v, err, f.all())
	}
}

func TestAnInstallationOfTheOwnerIsNeverTouched(t *testing.T) {
	t.Parallel()
	f := newFake()
	f.foreign = "/usr/local/bin/claude"
	if _, err := f.installer().Install(t.Context(), "claude", noProgress); domain.CodeOf(err) != protocol.InstallErrAlreadyInstalled || f.all() != "" {
		t.Fatalf("%v: %s", err, f.all())
	}
}

func TestAFailureStopsTheInstall(t *testing.T) {
	t.Parallel()
	for step, want := range map[string]string{
		"source":   "source",
		"latest":   "source latest",
		"begin":    "source latest begin",
		"download": "source latest begin download close",
		"unpack":   "source latest begin download unpack close",
		"check":    "source latest begin download unpack check close",
	} {
		f := newFake()
		f.fail[step] = domain.Fail(protocol.InstallErrVerification, "no")
		if _, err := f.installer().Install(t.Context(), "claude", noProgress); domain.CodeOf(err) != protocol.InstallErrVerification || f.all() != want {
			t.Errorf("%s: %v: %s", step, err, f.all())
		}
	}
	f := newFake()
	i := f.installer()
	i.Platform.Arch = "386"
	if _, err := i.Install(t.Context(), "claude", noProgress); domain.CodeOf(err) != protocol.InstallErrPlatform || f.all() != "" {
		t.Errorf("platform: %v: %s", err, f.all())
	}
}

func agent(t *testing.T, f *fake, file string) *app.Agent {
	t.Helper()
	a := &app.Agent{Installer: f.installer(), File: statefile.File{Path: file}, Logger: slog.New(slog.DiscardHandler), Now: time.Now}
	a.Start()
	t.Cleanup(a.Wait)
	return a
}

func command(id, cli string) protocol.Command {
	b, _ := json.Marshal(protocol.CLIInstall{RequestID: id, CLI: cli})
	return protocol.Command{Kind: protocol.CommandCLIInstall, Body: b}
}

func TestAgentRunsOneInstallAndKeepsItsOutcome(t *testing.T) {
	t.Parallel()
	f, file := newFake(), filepath.Join(t.TempDir(), "cli-install.json")
	f.hold = make(chan struct{})
	a := agent(t, f, file)
	if a.State() != nil {
		t.Fatal("a state before any install")
	}
	if err := a.Command(t.Context(), protocol.Command{Kind: protocol.CommandCancel}); !errors.Is(err, app.ErrNotInstallCommand) {
		t.Fatal(err)
	}
	for _, c := range []protocol.Command{command("q1", "claude"), command("q1", "claude"), command("q2", "codex"), command("q3", "gemini")} {
		if err := a.Command(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	if st := a.State(); st.RequestID != "q1" || st.Ended() {
		t.Fatalf("running: %+v", st)
	}
	close(f.hold)
	a.Wait()
	st := a.State()
	if st.RequestID != "q1" || st.Phase != protocol.InstallInstalled || st.Version != "2.1.400" || st.Validate() != nil {
		t.Fatalf("outcome: %+v", st)
	}
	select {
	case <-a.Changed():
	default:
		t.Fatal("no change was signalled")
	}
	if n := strings.Count(f.all(), "activate"); n != 1 {
		t.Fatalf("%d installs: %s", n, f.all())
	}
	// The outcome survives a restart, and the same command delivered again does nothing.
	b := agent(t, f, file)
	if got := b.State(); got == nil || *got != *st {
		t.Fatalf("after a restart: %+v", got)
	}
	f.calls = nil
	if err := b.Command(t.Context(), command("q1", "claude")); err != nil || f.all() != "" {
		t.Fatalf("%v: %s", err, f.all())
	}
}

func TestAgentReportsFailureCodes(t *testing.T) {
	t.Parallel()
	f := newFake()
	f.fail["download"] = domain.Fail(protocol.InstallErrProxy, "proxy at 10.0.0.1")
	a := agent(t, f, filepath.Join(t.TempDir(), "s.json"))
	if err := a.Command(t.Context(), command("q1", "codex")); err != nil {
		t.Fatal(err)
	}
	a.Wait()
	if st := a.State(); st.Phase != protocol.InstallFailed || st.Code != protocol.InstallErrProxy || st.Validate() != nil {
		t.Fatalf("%+v", st)
	}
}

func TestAnInstallCutShortByAStopIsInterrupted(t *testing.T) {
	t.Parallel()
	f, file := newFake(), filepath.Join(t.TempDir(), "s.json")
	f.hold = make(chan struct{})
	a := agent(t, f, file)
	ctx, stop := context.WithCancel(t.Context())
	if err := a.Command(ctx, command("q1", "claude")); err != nil {
		t.Fatal(err)
	}
	stop()
	a.Wait()
	if st := a.State(); st.Phase != protocol.InstallFailed || st.Code != protocol.InstallErrInterrupted || len(f.installed) != 0 {
		t.Fatalf("%+v", st)
	}
	// Killed: the file still says it runs.
	if err := (statefile.File{Path: file}).Save(protocol.CLIInstallState{RequestID: "q2", CLI: "codex",
		Phase: protocol.InstallUnpacking, At: "2026-12-12T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if st := agent(t, f, file).State(); st.RequestID != "q2" || st.Code != protocol.InstallErrInterrupted {
		t.Fatalf("%+v", st)
	}
}

func TestProgressPhases(t *testing.T) {
	t.Parallel()
	var phases []string
	_, err := newFake().installer().Install(t.Context(), "codex", func(p string, _ int, _ protocol.Version) { phases = append(phases, p) })
	want := []string{protocol.InstallPreparing, protocol.InstallDownloading, protocol.InstallDownloading, protocol.InstallUnpacking, protocol.InstallChecking}
	if err != nil || !slices.Equal(phases, want) {
		t.Fatalf("%v, %v", phases, err)
	}
}
