package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

type fakeFiles struct {
	req     *protocol.AgentUpdate
	status  *domain.AgentStatus
	result  *protocol.AgentUpdateResult
	saved   []protocol.AgentUpdateResult
	saveErr error
	// onStatus, if set, returns the status the daemon would have written by now.
	onStatus func() *domain.AgentStatus
}

func (f *fakeFiles) Request() (protocol.AgentUpdate, error) {
	if f.req == nil {
		return protocol.AgentUpdate{}, fs.ErrNotExist
	}
	return *f.req, nil
}

func (f *fakeFiles) SaveRequest(r protocol.AgentUpdate) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.req = &r
	return nil
}

func (f *fakeFiles) Status() (domain.AgentStatus, error) {
	if f.onStatus != nil {
		if s := f.onStatus(); s != nil {
			return *s, nil
		}
	}
	if f.status == nil {
		return domain.AgentStatus{}, fs.ErrNotExist
	}
	return *f.status, nil
}

func (f *fakeFiles) WriteStatus(s domain.AgentStatus) error { f.status = &s; return nil }

func (f *fakeFiles) Result() (*protocol.AgentUpdateResult, error) { return f.result, nil }

func (f *fakeFiles) SaveResult(r protocol.AgentUpdateResult) error {
	if err := r.Validate(); err != nil {
		return err
	}
	f.saved = append(f.saved, r)
	f.result = &r
	return nil
}

type fakeReleases struct {
	files      map[string]string
	downloaded []string
}

func (r *fakeReleases) Download(_ context.Context, v protocol.Version, name string, max int64, w io.Writer) error {
	r.downloaded = append(r.downloaded, "v"+v.String()+"/"+name)
	b, ok := r.files[name]
	if !ok {
		return errors.New("404")
	}
	if int64(len(b)) > max {
		return errors.New("too large")
	}
	_, err := io.WriteString(w, b)
	return err
}

type fakeBinary struct {
	calls    []string
	stageErr error
	smokeErr error
	archive  string
}

func (b *fakeBinary) Stage(_ context.Context, want [32]byte, fill func(io.Writer) error) error {
	b.calls = append(b.calls, "stage")
	var sb strings.Builder
	if err := fill(&sb); err != nil {
		return err
	}
	b.archive = sb.String()
	if want[0] != 0xab {
		return errors.New("checksum mismatch")
	}
	return b.stageErr
}

func (b *fakeBinary) Smoke(context.Context, protocol.Version) error {
	b.calls = append(b.calls, "smoke")
	return b.smokeErr
}
func (b *fakeBinary) Swap() error     { b.calls = append(b.calls, "swap"); return nil }
func (b *fakeBinary) Rollback() error { b.calls = append(b.calls, "rollback"); return nil }
func (b *fakeBinary) Discard()        { b.calls = append(b.calls, "discard") }

type fakeUnits struct{ calls []string }

func (u *fakeUnits) Restart(_ context.Context, unit string) error {
	u.calls = append(u.calls, "restart "+unit)
	return nil
}

func (u *fakeUnits) TryRestart(_ context.Context, unit string) error {
	u.calls = append(u.calls, "try-restart "+unit)
	return nil
}

func (u *fakeUnits) StartNoBlock(_ context.Context, unit string) error {
	u.calls = append(u.calls, "start "+unit)
	return nil
}

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }
func (c *clock) Sleep(_ context.Context, d time.Duration) error {
	c.t = c.t.Add(d)
	return nil
}

const asset = "kindevai-runner_1.5.0_linux_amd64.tar.gz"

func updater(files *fakeFiles) (*Updater, *fakeReleases, *fakeBinary, *fakeUnits, *clock) {
	rel := &fakeReleases{files: map[string]string{"SHA256SUMS": strings.Repeat("ab", 32) + "  " + asset + "\n", asset: "archive"}}
	bin, units, c := &fakeBinary{}, &fakeUnits{}, &clock{t: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)}
	return &Updater{Version: "1.4.0", GOOS: "linux", GOARCH: "amd64", Releases: rel, Binary: bin, Units: units, Files: files,
		Timeout: 120 * time.Second, Every: 2 * time.Second, Now: c.Now, Sleep: c.Sleep}, rel, bin, units, c
}

func request() *protocol.AgentUpdate { return &protocol.AgentUpdate{RequestID: "r1", Version: "1.5.0"} }

func TestUpdaterUpdates(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, rel, bin, units, c := updater(files)
	start := c.t
	files.onStatus = func() *domain.AgentStatus { // the new agent connects 6 s after the restart
		if c.t.Sub(start) >= 6*time.Second {
			return &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t}
		}
		return &domain.AgentStatus{Version: "1.4.0", AuthorizedAt: start.Add(-time.Hour)}
	}
	res, err := u.Run(context.Background())
	if err != nil || res == nil || res.Status != protocol.UpdateUpdated || res.From != "1.4.0" || res.Version != "1.5.0" {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if want := []string{"v1.5.0/SHA256SUMS", "v1.5.0/" + asset}; !slices.Equal(rel.downloaded, want) {
		t.Fatalf("downloaded %v", rel.downloaded)
	}
	if !slices.Equal(bin.calls, []string{"stage", "smoke", "swap"}) || bin.archive != "archive" {
		t.Fatalf("binary %v", bin.calls)
	}
	if !slices.Equal(units.calls, []string{"restart kindevai-runner"}) {
		t.Fatalf("units %v", units.calls)
	}
	// "updated" is recorded before the restart, so the new agent reports it on its first connect.
	if len(files.saved) == 0 || files.saved[0].Status != protocol.UpdateUpdated {
		t.Fatalf("saved %+v", files.saved)
	}
}

// KIN-232: the new agent that does not connect within the timeout is rolled back and the old one restarted.
func TestUpdaterRollsBack(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request(), status: &domain.AgentStatus{Version: "1.4.0", AuthorizedAt: time.Unix(0, 0)}}
	u, _, bin, units, c := updater(files)
	start := c.t
	res, err := u.Run(context.Background())
	if err != nil || res.Status != protocol.UpdateRolledBack || !strings.Contains(res.Error, "within 2m0s") {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if c.t.Sub(start) < 120*time.Second {
		t.Fatalf("gave up after %s", c.t.Sub(start))
	}
	if !slices.Equal(bin.calls, []string{"stage", "smoke", "swap", "rollback"}) {
		t.Fatalf("binary %v", bin.calls)
	}
	if !slices.Equal(units.calls, []string{"restart kindevai-runner", "restart kindevai-runner"}) {
		t.Fatalf("units %v", units.calls)
	}
	if last := files.saved[len(files.saved)-1]; last.Status != protocol.UpdateRolledBack {
		t.Fatalf("last result %+v", last)
	}
}

func TestUpdaterFailsWithoutReplacing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		setup   func(*Updater, *fakeReleases, *fakeBinary)
		wantErr string
		noFetch bool
	}{
		"checksum mismatch": {setup: func(_ *Updater, r *fakeReleases, _ *fakeBinary) {
			r.files["SHA256SUMS"] = strings.Repeat("cd", 32) + "  " + asset + "\n"
		}, wantErr: "checksum"},
		"asset not listed": {setup: func(_ *Updater, r *fakeReleases, _ *fakeBinary) {
			r.files["SHA256SUMS"] = strings.Repeat("ab", 32) + "  other.tar.gz\n"
		}, wantErr: "not listed"},
		"downgrade":    {setup: func(u *Updater, _ *fakeReleases, _ *fakeBinary) { u.Version = "1.6.0" }, wantErr: "not newer", noFetch: true},
		"same version": {setup: func(u *Updater, _ *fakeReleases, _ *fakeBinary) { u.Version = "1.5.0" }, wantErr: "not newer", noFetch: true},
		"dev build":    {setup: func(u *Updater, _ *fakeReleases, _ *fakeBinary) { u.Version = "dev" }, wantErr: "development build", noFetch: true},
		"old runner smoke": {setup: func(_ *Updater, _ *fakeReleases, b *fakeBinary) {
			b.smokeErr = errors.New("the new binary did not report the expected version")
		}, wantErr: "expected version"},
		"platform": {setup: func(u *Updater, _ *fakeReleases, _ *fakeBinary) { u.GOOS = "windows" }, wantErr: "platform", noFetch: true},
	} {
		files := &fakeFiles{req: request()}
		u, rel, bin, units, _ := updater(files)
		tc.setup(u, rel, bin)
		res, err := u.Run(context.Background())
		if err != nil || res == nil || res.Status != protocol.UpdateFailed || !strings.Contains(res.Error, tc.wantErr) {
			t.Errorf("%s: Run = %+v, %v", name, res, err)
			continue
		}
		if slices.Contains(bin.calls, "swap") {
			t.Errorf("%s: swapped", name)
		}
		if tc.noFetch && len(rel.downloaded) > 0 {
			t.Errorf("%s: downloaded %v", name, rel.downloaded)
		}
		wantUnits := []string{"try-restart kindevai-runner"}
		if tc.noFetch && name != "platform" { // refused versions: the daemon never asks for them, no restart to report
			wantUnits = nil
		}
		if !slices.Equal(units.calls, wantUnits) {
			t.Errorf("%s: units %v", name, units.calls)
		}
		if len(files.saved) != 1 || files.saved[0].Status != protocol.UpdateFailed {
			t.Errorf("%s: saved %+v", name, files.saved)
		}
	}
}

func TestUpdaterIdempotent(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request(), result: &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0",
		Status: protocol.UpdateUpdated, At: "2026-12-11T10:00:00Z"}}
	u, rel, _, units, _ := updater(files)
	if res, err := u.Run(context.Background()); res != nil || err != nil {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if len(rel.downloaded)+len(units.calls)+len(files.saved) != 0 {
		t.Fatal("a handled request ran again")
	}
	if _, err := (&Updater{Files: &fakeFiles{}}).Run(context.Background()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no request: %v", err)
	}
}

func command(t *testing.T, body string) protocol.Command {
	t.Helper()
	return protocol.Command{Epoch: "e", Seq: 1, ID: "agent-update/r1", Kind: protocol.CommandAgentUpdate, Body: json.RawMessage(body)}
}

func TestAgentCommand(t *testing.T) {
	t.Parallel()
	files, units := &fakeFiles{}, &fakeUnits{}
	a := &Agent{Version: "1.4.0", Files: files, Units: units}
	if err := a.Command(context.Background(), protocol.Command{Kind: protocol.CommandMirrorsPrune}); !errors.Is(err, ErrNotUpdateCommand) {
		t.Fatalf("other kind: %v", err)
	}
	if err := a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`)); err != nil {
		t.Fatal(err)
	}
	if files.req == nil || *files.req != *request() || !slices.Equal(units.calls, []string{"start kindevai-runner-update.service"}) {
		t.Fatalf("request %+v, units %v", files.req, units.calls)
	}
}

// KIN-232: untrusted input never reaches the updater: malformed bodies, extra fields (a URL), downgrades, a dev
// build and an already handled request are ACKed and ignored.
func TestAgentCommandIgnores(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		version, body string
		result        *protocol.AgentUpdateResult
	}{
		"malformed":   {"1.4.0", `{"requestId":`, nil},
		"url field":   {"1.4.0", `{"requestId":"r1","version":"1.5.0","url":"https://evil/x"}`, nil},
		"bad version": {"1.4.0", `{"requestId":"r1","version":"latest"}`, nil},
		"downgrade":   {"1.6.0", `{"requestId":"r1","version":"1.5.0"}`, nil},
		"dev build":   {"dev-abc", `{"requestId":"r1","version":"1.5.0"}`, nil},
		"handled": {"1.4.0", `{"requestId":"r1","version":"1.5.0"}`, &protocol.AgentUpdateResult{RequestID: "r1",
			Version: "1.5.0", Status: protocol.UpdateRolledBack, At: "2026-12-11T10:00:00Z"}},
	} {
		files, units := &fakeFiles{result: tc.result}, &fakeUnits{}
		a := &Agent{Version: tc.version, Files: files, Units: units}
		if err := a.Command(context.Background(), command(t, tc.body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if files.req != nil || len(units.calls) > 0 {
			t.Errorf("%s: acted on it", name)
		}
	}
}

func TestAgentReportsLocalFailureAndStatus(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	files := &fakeFiles{saveErr: errors.New("disk full")}
	a := &Agent{Version: "1.4.0", Files: files, Units: &fakeUnits{}, Now: func() time.Time { return at }}
	if a.LastResult() != nil {
		t.Fatal("no result yet")
	}
	_ = a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`))
	r := a.LastResult()
	if r == nil || r.Status != protocol.UpdateFailed || r.Validate() != nil || !strings.Contains(r.Error, "disk full") {
		t.Fatalf("LastResult = %+v", r)
	}
	a.Authorized()
	if files.status == nil || files.status.Version != "1.4.0" || !files.status.AuthorizedAt.Equal(at) {
		t.Fatalf("status %+v", files.status)
	}
}

// KIN-232 review: a second request while the update unit still runs is reported as failed (it would hang), and a
// local failure does not hide the outcome of a later request.
func TestAgentSecondRequestWhileRunning(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	files, units := &fakeFiles{}, &fakeUnits{}
	a := &Agent{Version: "1.4.0", Files: files, Units: units, Now: func() time.Time { return at }}
	_ = a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`))
	_ = a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`)) // re-delivered
	_ = a.Command(context.Background(), command(t, `{"requestId":"r2","version":"1.5.0"}`))
	if len(units.calls) != 1 || files.req.RequestID != "r1" {
		t.Fatalf("units %v, request %+v", units.calls, files.req)
	}
	if r := a.LastResult(); r == nil || r.RequestID != "r2" || r.Status != protocol.UpdateFailed || !strings.Contains(r.Error, "still running") {
		t.Fatalf("LastResult = %+v", r)
	}
	// r1 ended (its result exists): r3 starts the unit again and the r2 failure is no longer the latest outcome.
	files.result = &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", Status: protocol.UpdateFailed, At: "2026-12-11T10:00:00Z"}
	_ = a.Command(context.Background(), command(t, `{"requestId":"r3","version":"1.5.0"}`))
	if len(units.calls) != 2 || files.req.RequestID != "r3" {
		t.Fatalf("units %v, request %+v", units.calls, files.req)
	}
	files.result = &protocol.AgentUpdateResult{RequestID: "r3", Version: "1.5.0", Status: protocol.UpdateRolledBack, At: "2026-12-11T10:05:00Z"}
	if r := a.LastResult(); r == nil || r.RequestID != "r3" {
		t.Fatalf("LastResult = %+v", r)
	}
}

// KIN-232 review: a stopped unit (cancelled context) still restarts the daemon after the rollback.
func TestUpdaterRollbackSurvivesCancellation(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, bin, units, _ := updater(files)
	ctx, cancel := context.WithCancel(context.Background())
	u.Sleep = func(context.Context, time.Duration) error { cancel(); return context.Canceled }
	u.Units = ctxUnits{units}
	res, err := u.Run(ctx)
	if err != nil || res.Status != protocol.UpdateRolledBack || !slices.Contains(bin.calls, "rollback") {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if !slices.Equal(units.calls, []string{"restart kindevai-runner", "restart kindevai-runner"}) {
		t.Fatalf("units %v", units.calls)
	}
}

// ctxUnits fails a restart on a cancelled context, like systemctl would.
type ctxUnits struct{ *fakeUnits }

func (u ctxUnits) Restart(ctx context.Context, unit string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return u.fakeUnits.Restart(ctx, unit)
}
