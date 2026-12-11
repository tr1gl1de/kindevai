// Package systemctl starts and restarts the self-update's units (KIN-232) with a fixed argv, never a shell. Unit
// names come from constants; they are still checked, so nothing else can reach systemctl's argument list.
package systemctl

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Systemctl runs systemctl for the system manager, or the user's manager with User.
type Systemctl struct {
	User bool
	// Run executes the program with args and returns its combined output; nil: exec with a timeout.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

var unitRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}(\.service)?$`)

// ErrUnit: a unit name outside the allowed pattern.
var ErrUnit = errors.New("invalid unit name")

func (s Systemctl) do(ctx context.Context, verb, unit string, extra ...string) error {
	if !unitRE.MatchString(unit) {
		return fmt.Errorf("%w: %q", ErrUnit, unit)
	}
	var args []string
	if s.User {
		args = append(args, "--user")
	}
	args = append(append(append(args, verb), extra...), unit)
	run := s.Run
	if run == nil {
		run = execRun
	}
	out, err := run(ctx, "systemctl", args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("systemctl %s %s: %w: %s", verb, unit, err, msg)
	}
	return nil
}

// StartNoBlock queues the start of unit and returns at once (the daemon starts the update unit this way).
func (s Systemctl) StartNoBlock(ctx context.Context, unit string) error {
	return s.do(ctx, "start", unit, "--no-block")
}

// Restart restarts unit and waits for the job.
func (s Systemctl) Restart(ctx context.Context, unit string) error { return s.do(ctx, "restart", unit) }

// TryRestart restarts unit if it is running.
func (s Systemctl) TryRestart(ctx context.Context, unit string) error {
	return s.do(ctx, "try-restart", unit)
}

func execRun(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: fixed program, checked unit names
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}
