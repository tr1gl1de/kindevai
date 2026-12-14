//go:build unix

// Package pty starts terminal shells on a pseudo-terminal (github.com/creack/pty: the maintained, portable way to
// allocate a PTY on Linux and macOS). The shell is the leader of a new session with the PTY as its controlling
// terminal; Hangup and Kill reach its process group and, on Linux, every process of its session (background jobs of
// an interactive shell run in process groups of their own). On Linux the shell's exit is observed without reaping
// it (waitid WNOWAIT), so its leftover jobs are killed while its pid, and so its session id, cannot be reused.
package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"github.com/creack/pty"

	"github.com/tr1gl1de/kindevai/internal/runner/terminal/app"
)

// Spawner starts shells.
type Spawner struct{}

var _ app.Spawner = Spawner{}

// Start starts spec's shell on a new PTY of the given size. Only the PTY's slave end reaches the shell as
// stdin/stdout/stderr; every other descriptor of the runner (its WSS connection among them) is close-on-exec.
func (Spawner) Start(spec app.Spec) (app.Shell, error) {
	if spec.Path == "" {
		return nil, app.ErrNoShell
	}
	master, tty, err := pty.Open()
	if err != nil {
		return nil, fmt.Errorf("opening a pty: %w", err)
	}
	defer func() { _ = tty.Close() }()
	if err := pty.Setsize(master, winsize(spec.Cols, spec.Rows)); err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("sizing the pty: %w", err)
	}
	argv0 := spec.Argv0
	if argv0 == "" {
		argv0 = spec.Path
	}
	cmd := &exec.Cmd{Path: spec.Path, Args: []string{argv0}, Env: append([]string{}, spec.Env...), Dir: spec.Dir,
		Stdin: tty, Stdout: tty, Stderr: tty,
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}}
	if err := cmd.Start(); err != nil {
		_ = master.Close()
		return nil, fmt.Errorf("starting %s: %w", spec.Path, err)
	}
	return &shell{master: master, cmd: cmd, pid: cmd.Process.Pid}, nil
}

func winsize(cols, rows int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(min(max(cols, 1), 1000)), Rows: uint16(min(max(rows, 1), 1000))} //nolint:gosec // G115: bounded above
}

type shell struct {
	master *os.File
	cmd    *exec.Cmd
	pid    int
	once   sync.Once
	code   int
	mu     sync.Mutex // signals vs reaping: once reaped, the pid may belong to another process
	reaped bool
}

func (s *shell) Read(p []byte) (int, error) {
	n, err := s.master.Read(p)
	if err != nil && errors.Is(err, syscall.EIO) { // Linux: every slave end closed
		err = os.ErrClosed
	}
	return n, err
}

func (s *shell) Write(p []byte) (int, error) { return s.master.Write(p) }

func (s *shell) Resize(cols, rows int) error { return pty.Setsize(s.master, winsize(cols, rows)) }

func (s *shell) Hangup() error { return s.signal(syscall.SIGHUP) }

func (s *shell) Kill() error { return s.signal(syscall.SIGKILL) }

// signal reaches the shell's process group and every other process of its session; after the shell was reaped it
// does nothing (Wait already killed what was left).
func (s *shell) signal(sig syscall.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reaped {
		return nil
	}
	return s.signalLocked(sig)
}

func (s *shell) signalLocked(sig syscall.Signal) error {
	err := syscall.Kill(-s.pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		err = nil
	}
	signalSession(s.pid, sig)
	return err
}

// Wait waits for the shell's exit, kills whatever it left in its session (SIGHUP, then SIGKILL) and reaps it.
func (s *shell) Wait() int {
	s.once.Do(func() {
		s.code = -1
		if !awaitExit(s.pid) { // off Linux: reap first; leftovers keep the process group (and its id) alive
			_ = s.cmd.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			s.reaped = true
			for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGKILL} {
				_ = syscall.Kill(-s.pid, sig)
			}
		} else { // Linux: the shell stays a zombie, so its pid (= session id) is not reused yet
			s.mu.Lock()
			defer s.mu.Unlock()
			_ = s.signalLocked(syscall.SIGHUP)
			_ = s.signalLocked(syscall.SIGKILL)
			_ = s.cmd.Wait()
			s.reaped = true
		}
		if st := s.cmd.ProcessState; st != nil && st.Exited() {
			s.code = st.ExitCode()
		}
	})
	return s.code
}

func (s *shell) Close() error { return s.master.Close() }
