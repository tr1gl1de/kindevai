//go:build unix

package pty

import (
	"bytes"
	"io"
	"net"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/terminal/app"
)

// out collects a shell's output until it ends.
type out struct {
	mu   sync.Mutex
	b    bytes.Buffer
	done chan struct{}
}

func collect(sh app.Shell) *out {
	o := &out{done: make(chan struct{})}
	go func() {
		defer close(o.done)
		buf := make([]byte, 4096)
		for {
			n, err := sh.Read(buf)
			o.mu.Lock()
			o.b.Write(buf[:n])
			o.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return o
}

func (o *out) String() string { o.mu.Lock(); defer o.mu.Unlock(); return o.b.String() }

func (o *out) waitFor(t *testing.T, s string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(o.String(), s) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in %q", s, o.String())
		}
		time.Sleep(5 * time.Millisecond) //nolint:forbidigo // polling a real process with a deadline
	}
}

func start(t *testing.T, script string, env ...string) app.Shell {
	t.Helper()
	sh, err := Spawner{}.Start(app.Spec{Path: "/bin/sh", Argv0: "sh", Env: append([]string{"PATH=/usr/bin:/bin"}, env...),
		Dir: t.TempDir(), Cols: 100, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sh.Kill(); sh.Wait(); _ = sh.Close() })
	if script != "" {
		if _, err := sh.Write([]byte(script + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	return sh
}

// AC: exit propagation from a real shell on a PTY.
func TestShellExitStatus(t *testing.T) {
	t.Parallel()
	sh := start(t, "echo hello-$((40+2)); exit 7")
	o := collect(sh)
	if code := sh.Wait(); code != 7 {
		t.Fatalf("code %d", code)
	}
	o.waitFor(t, "hello-42")
}

func TestShellGetsTheSizeAndEnvironment(t *testing.T) {
	t.Parallel()
	sh := start(t, "stty size; echo marker=$MARKER; echo secret=${KINDEV_SECRET:-none}; exit 0", "MARKER=ok")
	o := collect(sh)
	sh.Wait()
	o.waitFor(t, "30 100")
	o.waitFor(t, "marker=ok")
	o.waitFor(t, "secret=none")
}

// AC: process group killed on close — Hangup ends the shell, Kill ends a background job in a process group of its
// own that ignores SIGHUP.
func TestHangupEndsTheShellAndItsJobs(t *testing.T) {
	t.Parallel()
	// set -m: the job gets its own process group; it ignores SIGHUP.
	sh := start(t, "set -m; (trap '' HUP; exec sleep 300) & echo job=$!; wait")
	o := collect(sh)
	jobRE := regexp.MustCompile(`job=(\d+)`) // not the echoed command line's "job=$!"
	deadline := time.Now().Add(10 * time.Second)
	for !jobRE.MatchString(o.String()) {
		if time.Now().After(deadline) {
			t.Fatalf("no job pid in %q", o.String())
		}
		time.Sleep(5 * time.Millisecond) //nolint:forbidigo // polling a real process with a deadline
	}
	pid := jobRE.FindStringSubmatch(o.String())[1]
	if err := sh.Hangup(); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- sh.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("shell survived SIGHUP")
	}
	_ = sh.Kill()
	if runtime.GOOS == "linux" {
		deadline = time.Now().Add(10 * time.Second)
		for {
			b, err := os.ReadFile("/proc/" + pid + "/stat")
			if err != nil || strings.Contains(string(b), ") Z ") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("background job %s still running", pid)
			}
			time.Sleep(5 * time.Millisecond) //nolint:forbidigo // polling a real process with a deadline
		}
	}
}

// AC: isolation — the shell inherits no socket of the runner (its WSS connection is close-on-exec).
func TestShellInheritsNoSockets(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("/proc/self/fd")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	c, err := net.Dial("tcp", ln.Addr().String()) // stands in for the runner's WSS connection
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	sh := start(t, "ls -l /proc/$$/fd; echo END; exit 0")
	o := collect(sh)
	sh.Wait()
	o.waitFor(t, "END")
	if strings.Contains(o.String(), "socket:") {
		t.Fatalf("socket inherited:\n%s", o)
	}
}

func TestMissingShellFails(t *testing.T) {
	t.Parallel()
	if _, err := (Spawner{}).Start(app.Spec{Path: "/nonexistent/shell", Cols: 80, Rows: 24}); err == nil {
		t.Fatal("started")
	}
}

var _ io.Reader = (*shell)(nil)
