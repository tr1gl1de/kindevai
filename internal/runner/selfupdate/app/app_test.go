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
	pendErr error
	// onStatus, if set, returns the status the daemon would have written by now.
	onStatus func() *domain.AgentStatus
	pending  *protocol.AgentUpdateResult
	marks    []string // "save <request>" / "clear" in order
}

func (f *fakeFiles) Pending() (*protocol.AgentUpdateResult, error) { return f.pending, nil }

func (f *fakeFiles) SavePending(r protocol.AgentUpdateResult) error {
	if f.pendErr != nil {
		return f.pendErr
	}
	if err := r.Validate(); err != nil {
		return err
	}
	f.pending = &r
	f.marks = append(f.marks, "save "+r.RequestID)
	return nil
}

func (f *fakeFiles) ClearPending() error {
	f.pending = nil
	f.marks = append(f.marks, "clear")
	return nil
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
func (b *fakeBinary) Swap(before func() error) error {
	if err := before(); err != nil {
		return err
	}
	b.calls = append(b.calls, "swap")
	return nil
}
func (b *fakeBinary) Rollback() error { b.calls = append(b.calls, "rollback"); return nil }
func (b *fakeBinary) Discard()        { b.calls = append(b.calls, "discard") }

type fakeUnits struct{ calls []string }

func (u *fakeUnits) Restart(_ context.Context, unit string) error {
	u.calls = append(u.calls, "restart "+unit)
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
		if len(units.calls) != 0 { // KIN-257: nothing was replaced, the daemon reports the result without a restart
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

// KIN-232 review, KIN-257: a second request while the update unit still runs is ignored (it would hang, and a local
// failure would hide the running update's outcome); once that one ended, a new request starts the unit again.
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
	if r := a.LastResult(); r != nil { // KIN-257: ignored (the Control Plane refuses overlaps); no local failure hides r1
		t.Fatalf("LastResult = %+v", r)
	}
	// r1 ended (its result exists): r3 starts the unit again.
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

// KIN-259: a stop of the update unit while it waits for the new agent rolls back at once, inside TimeoutStopSec,
// instead of waiting out the timeout.
func TestUpdaterStopDuringWaitRollsBackAtOnce(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, bin, units, c := updater(files)
	start := c.t
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u.Sleep = func(ctx context.Context, d time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.t = c.t.Add(d)
		if c.t.Sub(start) >= 10*time.Second {
			cancel() // systemctl stop
		}
		return nil
	}
	u.Units = ctxUnits{units}
	res, err := u.Run(ctx)
	if err != nil || res.Status != protocol.UpdateRolledBack || !slices.Contains(bin.calls, "rollback") {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if waited := c.t.Sub(start); waited >= u.Timeout {
		t.Fatalf("waited %s after the stop", waited)
	}
	if !slices.Equal(units.calls, []string{"restart kindevai-runner", "restart kindevai-runner"}) {
		t.Fatalf("units %v", units.calls)
	}
}

// KIN-259: the swap leaves a pending marker until the outcome is final, so a killed updater can be recovered.
func TestUpdaterPendingMarker(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, _, _, c := updater(files)
	start := c.t
	var during *protocol.AgentUpdateResult
	files.onStatus = func() *domain.AgentStatus {
		during = files.pending
		if c.t.Sub(start) >= 4*time.Second {
			return &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t}
		}
		return nil
	}
	if res, err := u.Run(context.Background()); err != nil || res.Status != protocol.UpdateUpdated {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if during == nil || during.RequestID != "r1" || during.Version != "1.5.0" || during.From != "1.4.0" {
		t.Fatalf("marker while waiting %+v", during)
	}
	if files.pending != nil || !slices.Equal(files.marks, []string{"save r1", "clear"}) {
		t.Fatalf("marker after the update %+v, %v", files.pending, files.marks)
	}
	// Rolled back: cleared too. Failed before the swap: never written.
	files = &fakeFiles{req: request()}
	u, _, _, _, _ = updater(files)
	if res, _ := u.Run(context.Background()); res.Status != protocol.UpdateRolledBack || files.pending != nil ||
		!slices.Equal(files.marks, []string{"save r1", "clear"}) {
		t.Fatalf("rolled back: %+v, marks %v", res, files.marks)
	}
	files = &fakeFiles{req: request()}
	u, rel, _, _, _ := updater(files)
	delete(rel.files, asset)
	if res, _ := u.Run(context.Background()); res.Status != protocol.UpdateFailed || len(files.marks) != 0 {
		t.Fatalf("failed: %+v, marks %v", res, files.marks)
	}
}

// KIN-259: an updater killed mid-wait (reboot, OOM, SIGKILL) left the marker; the next run confirms the new agent or
// rolls it back. A daemon that already runs the target is not restarted.
func TestUpdaterRecoversInterruptedUpdate(t *testing.T) {
	t.Parallel()
	marker := func(at time.Time) *protocol.AgentUpdateResult {
		return &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated,
			At: at.UTC().Format(time.RFC3339)}
	}
	t.Run("confirmed", func(t *testing.T) {
		t.Parallel()
		files := &fakeFiles{req: request()}
		u, rel, bin, units, c := updater(files)
		u.Version = "1.5.0" // the swapped binary runs the updater
		files.pending = marker(c.t.Add(-time.Hour))
		files.result = &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", Status: protocol.UpdateUpdated, At: files.pending.At}
		files.status = &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t.Add(-time.Minute)}
		res, err := u.Run(context.Background())
		if err != nil || res == nil || res.RequestID != "r1" || res.Status != protocol.UpdateUpdated {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		if files.pending != nil || len(bin.calls)+len(units.calls)+len(rel.downloaded) != 0 {
			t.Fatalf("marker %+v, binary %v, units %v, downloads %v", files.pending, bin.calls, units.calls, rel.downloaded)
		}
	})
	t.Run("never connects", func(t *testing.T) {
		t.Parallel()
		files := &fakeFiles{req: request()}
		u, _, bin, units, c := updater(files)
		u.Version = "1.5.0"
		start := c.t
		files.pending = marker(c.t.Add(-time.Hour))
		files.status = &domain.AgentStatus{Version: "1.4.0", AuthorizedAt: c.t.Add(-2 * time.Hour)}
		res, err := u.Run(context.Background())
		if err != nil || res == nil || res.RequestID != "r1" || res.Status != protocol.UpdateRolledBack {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		if waited := c.t.Sub(start); waited < u.Timeout { // the daemon gets the whole timeout from now
			t.Fatalf("gave up after %s", waited)
		}
		// The old status: restarted once before the wait (killed before its restart?), and again after the rollback.
		if !slices.Equal(bin.calls, []string{"rollback"}) ||
			!slices.Equal(units.calls, []string{"restart kindevai-runner", "restart kindevai-runner"}) {
			t.Fatalf("binary %v, units %v", bin.calls, units.calls)
		}
		if files.pending != nil || files.result == nil || files.result.Status != protocol.UpdateRolledBack {
			t.Fatalf("marker %+v, result %+v", files.pending, files.result)
		}
	})
	t.Run("then a new request", func(t *testing.T) {
		t.Parallel()
		files := &fakeFiles{req: &protocol.AgentUpdate{RequestID: "r2", Version: "1.6.0"}}
		u, rel, _, _, c := updater(files)
		u.Version = "1.5.0"
		files.pending = marker(c.t.Add(-time.Hour))
		files.status = &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t.Add(-time.Minute)}
		_, _ = u.Run(context.Background())
		if len(files.saved) == 0 || files.saved[0].RequestID != "r1" || files.saved[0].Status != protocol.UpdateUpdated {
			t.Fatalf("recovered result %+v", files.saved)
		}
		if len(rel.downloaded) != 0 { // inside the cooldown of the recovered outcome
			t.Fatalf("downloaded %v", rel.downloaded)
		}
	})
	t.Run("corrupt marker", func(t *testing.T) {
		t.Parallel()
		files := &fakeFiles{req: request()}
		u, _, _, _, _ := updater(files)
		files.pending = &protocol.AgentUpdateResult{RequestID: "r0", Version: "latest", Status: protocol.UpdateUpdated, At: "x"}
		if res, err := u.Run(context.Background()); err != nil || res == nil || res.RequestID != "r1" {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		if files.marks[0] != "clear" {
			t.Fatalf("marks %v", files.marks)
		}
	})
}

// KIN-259: the runner's user can write a request and start the update unit itself; a new attempt within a minute of
// the previous outcome is refused without downloading anything.
func TestUpdaterCooldown(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ago      time.Duration
		download bool
	}{"30s ago": {30 * time.Second, false}, "2m ago": {2 * time.Minute, true}} {
		files := &fakeFiles{req: request()}
		u, rel, _, units, c := updater(files)
		files.result = &protocol.AgentUpdateResult{RequestID: "r0", Version: "1.5.0", Status: protocol.UpdateFailed,
			Error: "boom", At: c.t.Add(-tc.ago).Format(time.RFC3339)}
		res, err := u.Run(context.Background())
		if err != nil || res == nil || res.RequestID != "r1" {
			t.Errorf("%s: Run = %+v, %v", name, res, err)
			continue
		}
		if got := len(rel.downloaded) > 0; got != tc.download {
			t.Errorf("%s: downloaded %v", name, rel.downloaded)
		}
		if !tc.download && (res.Status != protocol.UpdateFailed || !strings.Contains(res.Error, "less than a minute") ||
			len(units.calls) != 0) {
			t.Errorf("%s: %+v, units %v", name, res, units.calls)
		}
	}
}

// KIN-259: the daemon starts the update unit when it starts with a marker left over, so an update interrupted by a
// reboot is finished (confirmed or rolled back) without the Owner.
func TestAgentResumesInterruptedUpdate(t *testing.T) {
	t.Parallel()
	files, units := &fakeFiles{}, &fakeUnits{}
	a := &Agent{Version: "1.5.0", Files: files, Units: units}
	a.Resume(context.Background())
	if len(units.calls) != 0 {
		t.Fatalf("no marker: %v", units.calls)
	}
	files.pending = &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", Status: protocol.UpdateUpdated, At: "2026-12-11T10:00:00Z"}
	a.Resume(context.Background())
	if !slices.Equal(units.calls, []string{"start kindevai-runner-update.service"}) {
		t.Fatalf("units %v", units.calls)
	}
}

// KIN-259 review: the marker is written before the binary is replaced, so no kill can leave a swapped binary without
// one; without a marker there is no swap at all.
func TestUpdaterMarkerBeforeSwap(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, bin, _, _ := updater(files)
	var swapped bool
	u.Binary = &markerBinary{fakeBinary: bin, check: func() { swapped = files.pending != nil }}
	_, _ = u.Run(context.Background())
	if !swapped {
		t.Fatal("swapped without a marker")
	}
	files = &fakeFiles{req: request(), pendErr: errors.New("read-only file system")}
	u, _, bin, units, _ := updater(files)
	res, err := u.Run(context.Background())
	if err != nil || res.Status != protocol.UpdateFailed || slices.Contains(bin.calls, "swap") ||
		!strings.Contains(res.Error, "read-only") || len(units.calls) != 0 {
		t.Fatalf("Run = %+v, %v; binary %v, units %v", res, err, bin.calls, units.calls)
	}
}

type markerBinary struct {
	*fakeBinary
	check func()
}

func (b *markerBinary) Swap(before func() error) error {
	return b.fakeBinary.Swap(func() error {
		if err := before(); err != nil {
			return err
		}
		b.check()
		return nil
	})
}

// KIN-259 review: killed between the swap and the restart, the old daemon still runs and never starts the unit;
// the next run restarts it once before it waits, instead of rolling back a healthy binary.
func TestUpdaterRecoveryRestartsAnOldDaemon(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, bin, units, c := updater(files)
	u.Version = "1.5.0"
	files.pending = &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated,
		At: c.t.Add(-time.Hour).Format(time.RFC3339)}
	files.status = &domain.AgentStatus{Version: "1.4.0", AuthorizedAt: c.t.Add(-30 * time.Minute)}
	restarted := false
	u.Units = &hookUnits{fakeUnits: units, onRestart: func() { restarted = true }}
	files.onStatus = func() *domain.AgentStatus {
		if restarted {
			return &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t}
		}
		return nil
	}
	res, err := u.Run(context.Background())
	if err != nil || res == nil || res.Status != protocol.UpdateUpdated || slices.Contains(bin.calls, "rollback") {
		t.Fatalf("Run = %+v, %v; binary %v", res, err, bin.calls)
	}
	if !slices.Equal(units.calls, []string{"restart kindevai-runner"}) {
		t.Fatalf("units %v", units.calls)
	}
}

type hookUnits struct {
	*fakeUnits
	onRestart func()
}

func (u *hookUnits) Restart(ctx context.Context, unit string) error {
	u.onRestart()
	return u.fakeUnits.Restart(ctx, unit)
}

// KIN-259 review: a refused attempt keeps the previous outcome's time, so repeated attempts cannot extend the
// cooldown forever.
func TestUpdaterCooldownDoesNotExtend(t *testing.T) {
	t.Parallel()
	files := &fakeFiles{req: request()}
	u, _, _, _, c := updater(files)
	prevAt := c.t.Add(-30 * time.Second).Format(time.RFC3339)
	files.result = &protocol.AgentUpdateResult{RequestID: "r0", Version: "1.5.0", Status: protocol.UpdateFailed, Error: "x", At: prevAt}
	res, _ := u.Run(context.Background())
	if res.Status != protocol.UpdateFailed || res.At != prevAt {
		t.Fatalf("refused attempt %+v", res)
	}
	c.t = c.t.Add(40 * time.Second) // 70 s after the previous outcome
	files.req = &protocol.AgentUpdate{RequestID: "r2", Version: "1.5.0"}
	files.onStatus = func() *domain.AgentStatus { return &domain.AgentStatus{Version: "1.5.0", AuthorizedAt: c.t} }
	if res, _ := u.Run(context.Background()); res.RequestID != "r2" || res.Status != protocol.UpdateUpdated {
		t.Fatalf("after the cooldown %+v", res)
	}
}

// KIN-257: the daemon watches the result of the request it handed to the update unit and signals the reporter when
// it appears, so a failure before the swap is reported without a restart; a local failure is signalled too.
func TestAgentSignalsOutcome(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	files, units := &fakeFiles{}, &fakeUnits{}
	a := &Agent{Version: "1.4.0", Files: files, Units: units, Now: func() time.Time { return at }}
	signalled := func() bool {
		select {
		case <-a.Changed():
			return true
		default:
			return false
		}
	}
	a.poll()
	if signalled() {
		t.Fatal("nothing running: no signal")
	}
	_ = a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`))
	a.poll()
	if signalled() {
		t.Fatal("no result yet: no signal")
	}
	files.result = &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", Status: protocol.UpdateFailed, Error: "HTTP 404",
		At: "2026-12-11T10:00:00Z"}
	a.poll()
	if !signalled() {
		t.Fatal("the outcome was not signalled")
	}
	if r := a.LastResult(); r == nil || r.RequestID != "r1" || r.Status != protocol.UpdateFailed {
		t.Fatalf("LastResult = %+v", r)
	}
	a.poll()
	if signalled() {
		t.Fatal("signalled twice")
	}
	// The request finished: a new one starts the unit again.
	_ = a.Command(context.Background(), command(t, `{"requestId":"r2","version":"1.5.0"}`))
	if len(units.calls) != 2 {
		t.Fatalf("units %v", units.calls)
	}
	// A local failure (the unit cannot start) is signalled at once.
	files.saveErr = errors.New("disk full")
	files.result = &protocol.AgentUpdateResult{RequestID: "r2", Version: "1.5.0", Status: protocol.UpdateFailed, At: "2026-12-11T10:01:00Z"}
	_ = a.Command(context.Background(), command(t, `{"requestId":"r3","version":"1.5.0"}`))
	if !signalled() {
		t.Fatal("a local failure was not signalled")
	}
}

// KIN-257 review: a request the runner refuses (not newer, a dev build) is reported as failed, so the Control Plane
// does not keep it running for the whole update window.
func TestAgentReportsRefusedRequest(t *testing.T) {
	t.Parallel()
	for name, own := range map[string]string{"not newer": "1.5.0", "dev build": "dev-abc"} {
		files, units := &fakeFiles{}, &fakeUnits{}
		a := &Agent{Version: own, Files: files, Units: units}
		_ = a.Command(context.Background(), command(t, `{"requestId":"r1","version":"1.5.0"}`))
		r := a.LastResult()
		if r == nil || r.RequestID != "r1" || r.Status != protocol.UpdateFailed || files.req != nil || len(units.calls) != 0 {
			t.Errorf("%s: LastResult = %+v, units %v", name, r, units.calls)
		}
		select {
		case <-a.Changed():
		default:
			t.Errorf("%s: not signalled", name)
		}
	}
}
