package process

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
)

// KIN-138: an attempt's process inherits no socket of the runner — neither its WSS connection to the Control Plane
// (the terminal's only transport) nor any control socket — so an agent cannot speak terminal.* frames itself.
func TestLaunchedProcessInheritsNoSockets(t *testing.T) {
	t.Parallel()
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
	l := &Launcher{Program: "/bin/sh", Args: []string{"-c", "ls -l /proc/$$/fd; echo END", "sh"}, Env: []string{},
		Poll: 10 * time.Millisecond}
	out := &syncBuf{}
	p, err := l.Launch(t.Context(), app.LaunchSpec{Dir: t.TempDir(), Scenario: "x", Attempt: 1, Stdout: out, Stderr: out})
	if err != nil {
		t.Fatal(err)
	}
	p.Wait()
	if s := out.String(); !strings.Contains(s, "END") || strings.Contains(s, "socket:") {
		t.Fatalf("fds of the attempt:\n%s", s)
	}
}
