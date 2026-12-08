package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	terminalapp "github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	terminal "github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

type demoTermRunners struct{}

func (demoTermRunners) Approved(context.Context, string) (bool, error) { return true, nil }

type demoTermEvents struct{}

func (demoTermEvents) Opened(context.Context, terminal.Session, bool) error { return nil }
func (demoTermEvents) Closed(context.Context, terminal.Session, string, int, time.Time) error {
	return nil
}

type demoTermClient struct {
	mu     sync.Mutex
	out    strings.Builder
	exited chan string
}

func (c *demoTermClient) Opened(context.Context, terminal.Session, bool) error { return nil }
func (c *demoTermClient) Output(_ context.Context, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.out.Write(data)
	return nil
}
func (c *demoTermClient) Warn(context.Context, string, time.Duration) error { return nil }
func (c *demoTermClient) Exit(_ context.Context, reason string, _ int)      { c.exited <- reason }
func (c *demoTermClient) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.String()
}

func demoBroker(t *testing.T) *terminalapp.Broker {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b := &terminalapp.Broker{Key: key, Runners: demoTermRunners{}, Events: demoTermEvents{}, NewID: rand.Text}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return b
}

var demoOwner = auth.Principal{UserID: "u1", Login: "demo", Owner: true}

// AC (KIN-183): in demo mode the seeded online runner's terminal opens on a simulated shell that answers a few
// commands and exits; it runs nothing.
func TestDemoTerminalOpensASimulatedShell(t *testing.T) {
	t.Parallel()
	b := demoBroker(t)
	stop := startDemoTerminal(t.Context(), &demoInfo{OnlineRunners: []string{"r1"}}, b)
	defer stop()
	deadline := time.Now().Add(5 * time.Second)
	for b.Precheck(t.Context(), demoOwner, "r1") != nil {
		if time.Now().After(deadline) {
			t.Fatalf("the demo terminal is not offered: %v", b.Precheck(t.Context(), demoOwner, "r1"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	c := &demoTermClient{exited: make(chan string, 1)}
	h, err := b.Open(t.Context(), terminalapp.OpenRequest{Actor: demoOwner, RunnerID: "r1", Cols: 80, Rows: 24}, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"hostname\r", "rm -rf /\r", "\x1b[Ahelp\x7f\x7f\x7f\x7fpwd\r", "exit\r"} {
		if err := h.Input(t.Context(), []byte(in)); err != nil && !errors.Is(err, terminalapp.ErrClosed) {
			t.Fatal(err)
		}
	}
	select {
	case reason := <-c.exited:
		if reason != "exited" {
			t.Errorf("exit reason %q", reason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the simulated shell did not exit")
	}
	out := c.text()
	for _, want := range []string{"simulated shell", "build-01\r\n", "rm: not available in the demo terminal",
		"/var/lib/kindevai-runner", "logout"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[A") {
		t.Errorf("an arrow key was echoed:\n%s", out)
	}
}

// AC (KIN-183): outside demo mode no simulated shell is attached: the runner stays offline for the terminal.
func TestNoDemoTerminalOutsideDemoMode(t *testing.T) {
	t.Parallel()
	b := demoBroker(t)
	startDemoTerminal(t.Context(), nil, b)()
	if err := b.Precheck(t.Context(), demoOwner, "r1"); !errors.Is(err, terminal.ErrOffline) {
		t.Fatalf("precheck without the demo = %v, want offline", err)
	}
}

// AC (KIN-205): the demo shell prints a 24-bit (truecolor) sample, foreground and background, so the visual suite can
// check that the runner terminal shows truecolor output under the CSP.
func TestDemoTerminalPrintsATruecolorSample(t *testing.T) {
	t.Parallel()
	sh := &demoShell{host: "build-01"}
	out := sh.run("colors")
	for _, want := range []string{"\x1b[38;2;255;121;0m", "\x1b[48;2;46;91;255m", "\x1b[0m"} {
		if !strings.Contains(out, want) {
			t.Errorf("colors output lacks %q:\n%q", want, out)
		}
	}
	if !strings.Contains(sh.run("help"), "colors") {
		t.Error("help does not list colors")
	}
}
