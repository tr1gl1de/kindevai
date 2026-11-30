//go:build unix

package cliagent

import (
	"archive/zip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// AC (KIN-124): agent-exec unpacks the archives before the CLI starts; a cancel during the extraction, a timeout or
// an extraction that cannot report means the CLI never starts.
func TestUnpackThenExec(t *testing.T) {
	t.Parallel()
	archive := func() string {
		p := filepath.Join(t.TempDir(), "01-a.zip")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		w, _ := zw.Create("x.txt")
		_, _ = w.Write([]byte("hi"))
		_ = zw.Close()
		_ = f.Close()
		return p
	}
	never := func(time.Duration) (ExecEnd, error) { t.Error("the CLI started"); return ExecEnd{}, nil }

	p := archive()
	end, err := unpackThenExec([]string{p}, make(chan os.Signal), time.Minute, func(left time.Duration) (ExecEnd, error) {
		if b, err := os.ReadFile(filepath.Join(p+".d", "x.txt")); err != nil || string(b) != "hi" || left > time.Minute {
			t.Errorf("not unpacked before the CLI: %q %v", b, err)
		}
		return ExecEnd{Code: 3}, nil
	})
	if err != nil || end.Code != 3 {
		t.Fatalf("run %+v %v", end, err)
	}

	sig := make(chan os.Signal, 1)
	sig <- syscall.SIGTERM
	if end, err := unpackThenExec([]string{archive()}, sig, time.Minute, never); err != nil || !end.Signaled {
		t.Fatalf("cancelled %+v %v", end, err)
	}
	if end, err := unpackThenExec([]string{archive()}, make(chan os.Signal), time.Nanosecond, never); err != nil || !end.TimedOut {
		t.Fatalf("timed out %+v %v", end, err)
	}
	q := archive()
	if err := os.WriteFile(filepath.Join(filepath.Dir(q), "UNPACKED.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := unpackThenExec([]string{q}, make(chan os.Signal), time.Minute, never); err == nil {
		t.Fatal("an unreportable extraction ran the CLI")
	}
}
