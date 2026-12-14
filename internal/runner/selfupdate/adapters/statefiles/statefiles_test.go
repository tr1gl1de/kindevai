package statefiles

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

func files(t *testing.T) Files {
	t.Helper()
	return Files{DataDir: t.TempDir(), StateDir: t.TempDir()}
}

func TestRequestRoundTrip(t *testing.T) {
	t.Parallel()
	f := files(t)
	if _, err := f.Request(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing request: %v", err)
	}
	want := protocol.AgentUpdate{RequestID: "r1", Version: "1.5.0"}
	if err := f.SaveRequest(want); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(f.DataDir, domain.RequestFile))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if got, err := f.Request(); err != nil || got != want {
		t.Fatalf("Request = %+v, %v", got, err)
	}
	if err := f.SaveRequest(protocol.AgentUpdate{RequestID: "r1", Version: "latest"}); err == nil {
		t.Fatal("an invalid request was saved")
	}
}

// KIN-232: the updater (root on a system install) never follows a link planted in the runner's data dir, and
// reads at most MaxStateFile bytes.
func TestRequestRefusesSymlinkAndOversized(t *testing.T) {
	t.Parallel()
	f := files(t)
	target := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(target, []byte(`{"requestId":"r1","version":"1.5.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(f.DataDir, domain.RequestFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Request(); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("symlinked request: %v", err)
	}
	g := files(t)
	big := `{"requestId":"r1","version":"1.5.0"` + strings.Repeat(" ", domain.MaxStateFile) + `}`
	if err := os.WriteFile(filepath.Join(g.DataDir, domain.RequestFile), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Request(); !errors.Is(err, domain.ErrStateFile) {
		t.Fatalf("oversized request: %v", err)
	}
	h := files(t)
	if err := os.Mkdir(filepath.Join(h.DataDir, domain.RequestFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Request(); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("directory request: %v", err)
	}
}

func TestStatusAndResult(t *testing.T) {
	t.Parallel()
	f := files(t)
	at := time.Date(2026, 12, 11, 10, 0, 0, 5, time.UTC)
	if err := f.WriteStatus(domain.AgentStatus{Version: "1.5.0", AuthorizedAt: at}); err != nil {
		t.Fatal(err)
	}
	if s, err := f.Status(); err != nil || !s.AuthorizedAt.Equal(at) {
		t.Fatalf("Status = %+v, %v", s, err)
	}
	if r, err := f.Result(); r != nil || err != nil {
		t.Fatalf("no result: %v %v", r, err)
	}
	res := protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateFailed,
		Error: "checksum mismatch", At: "2026-12-11T10:00:00Z"}
	if err := f.SaveResult(res); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(f.StateDir, domain.ResultFile))
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("result mode %v", st.Mode())
	}
	if got, err := f.Result(); err != nil || *got != res {
		t.Fatalf("Result = %+v, %v", got, err)
	}
	if r, err := (Files{DataDir: f.DataDir}).Result(); r != nil || err != nil {
		t.Fatal("no state dir: no result")
	}
}

// KIN-259: the pending marker lives in the updater's state dir (root's on a system install), readable by the daemon,
// and is removed once the outcome is final.
func TestPendingMarker(t *testing.T) {
	t.Parallel()
	f := files(t)
	if p, err := f.Pending(); p != nil || err != nil {
		t.Fatalf("no marker: %v %v", p, err)
	}
	if err := f.ClearPending(); err != nil {
		t.Fatalf("clearing a missing marker: %v", err)
	}
	want := protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated,
		At: "2026-12-11T10:00:00Z"}
	if err := f.SavePending(want); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(f.StateDir, domain.PendingFile))
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("marker mode %v", st.Mode())
	}
	if got, err := f.Pending(); err != nil || got == nil || *got != want {
		t.Fatalf("Pending = %+v, %v", got, err)
	}
	if err := f.ClearPending(); err != nil {
		t.Fatal(err)
	}
	if p, err := f.Pending(); p != nil || err != nil {
		t.Fatalf("cleared marker: %v %v", p, err)
	}
	if p, err := (Files{DataDir: f.DataDir}).Pending(); p != nil || err != nil {
		t.Fatal("no state dir: no marker")
	}
}

// KIN-344: systemd before 254 keeps a user unit's state below ~/.config, so the result is there; the daemon finds it. A
// result in the state directory of newer versions wins.
func TestResultWhereOlderSystemdKeepsIt(t *testing.T) {
	t.Parallel()
	old, now := t.TempDir(), t.TempDir()
	write := func(dir, request string) {
		t.Helper()
		res := protocol.AgentUpdateResult{RequestID: request, Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated, At: "2026-12-14T10:00:00Z"}
		f := Files{StateDir: dir}
		if err := errors.Join(f.SaveResult(res), f.SavePending(res)); err != nil {
			t.Fatal(err)
		}
	}
	daemon := Files{StateDir: filepath.Join(now, "missing"), OldStateDir: old}
	if r, err := daemon.Result(); r != nil || err != nil {
		t.Fatalf("no result yet: %+v %v", r, err)
	}
	write(old, "r1")
	for name, read := range map[string]func() (*protocol.AgentUpdateResult, error){"result": daemon.Result, "pending": daemon.Pending} {
		if r, err := read(); err != nil || r == nil || r.RequestID != "r1" {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
	write(now, "r2")
	daemon.StateDir = now
	if r, err := daemon.Result(); err != nil || r == nil || r.RequestID != "r2" {
		t.Fatalf("the newer place: %+v %v", r, err)
	}
}
