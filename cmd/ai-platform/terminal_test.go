package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	terminalapp "github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	terminal "github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

type yes struct{}

func (yes) Approved(context.Context, string) (bool, error) { return true, nil }

type noEvents struct{}

func (noEvents) Opened(context.Context, terminal.Session, bool) error { return nil }
func (noEvents) Closed(context.Context, terminal.Session, string, int, time.Time) error {
	return nil
}

type exits struct{ c chan string }

func (exits) Opened(context.Context, terminal.Session, bool) error { return nil }
func (exits) Output(context.Context, []byte) error                 { return nil }
func (exits) Warn(context.Context, string, time.Duration) error    { return nil }
func (e exits) Exit(_ context.Context, reason string, _ int)       { e.c <- reason }

// KIN-139: the gateway accepts terminal.output / terminal.exit (before, an unknown type closed the runner link),
// sends the terminal key in runner.authorized and tells the broker about the runner's link and capability.
func TestAttachTerminalRoutesRunnerMessages(t *testing.T) {
	t.Parallel()
	_, priv, _ := ed25519.GenerateKey(nil)
	b := &terminalapp.Broker{Key: priv, Runners: yes{}, Events: noEvents{}, NewID: func() string { return "s1" }}
	var capsSeen bool
	gw := &runnersgw.Handler{Messages: map[string]runnersgw.MessageFunc{
		protocol.TypeCapabilities: func(context.Context, runnersapp.Session, protocol.Envelope) error { capsSeen = true; return nil },
	}}
	if err := attachTerminal(gw, b, "PUBKEY"); err != nil {
		t.Fatal(err)
	}
	if attachTerminal(&runnersgw.Handler{}, b, "K") == nil {
		t.Fatal("wired without a capabilities handler")
	}
	if gw.TerminalKey != "PUBKEY" || len(gw.Sessions) != 1 {
		t.Fatalf("gateway %+v", gw)
	}
	var mu sync.Mutex
	var sent []string
	sess := runnersapp.Session{ID: "c1", RunnerID: "r1", Send: func(_ context.Context, typ string, _ any) error {
		mu.Lock()
		sent = append(sent, typ)
		mu.Unlock()
		return nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { gw.Sessions[0](ctx, sess); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	env := func(typ string, v any) protocol.Envelope {
		raw, _ := json.Marshal(v)
		return protocol.Envelope{Type: typ, Payload: raw}
	}
	owner := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := gw.Messages[protocol.TypeCapabilities](t.Context(), sess, env(protocol.TypeCapabilities, protocol.Capabilities{Terminal: true})); err != nil {
			t.Fatal(err)
		}
		if b.Precheck(t.Context(), owner, "r1") == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("capability not routed to the broker")
		}
		time.Sleep(time.Millisecond)
	}
	if !capsSeen {
		t.Fatal("telemetry's capabilities handler bypassed")
	}
	c := exits{c: make(chan string, 1)}
	if _, err := b.Open(t.Context(), terminalapp.OpenRequest{Actor: owner, RunnerID: "r1", Cols: 80, Rows: 24}, c); err != nil {
		t.Fatal(err)
	}
	if err := gw.Messages[protocol.TypeTerminalOutput](t.Context(), sess, env(protocol.TypeTerminalOutput,
		protocol.TerminalOutput{Session: "unknown", Data: []byte("x")})); err != nil {
		t.Fatalf("output for no session closed the link: %v", err)
	}
	if err := gw.Messages[protocol.TypeTerminalExit](t.Context(), sess, env(protocol.TypeTerminalExit,
		protocol.TerminalExit{Session: "s1", Reason: "exited", Code: 0})); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-c.c:
		if r != "exited" {
			t.Fatalf("reason %s", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exit not relayed")
	}
}

func TestTerminalFlags(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		args []string
		env  map[string]string
		rec  bool
		ok   bool
	}{
		{nil, nil, false, true},
		{[]string{"-terminal-recording"}, nil, true, true},
		{nil, map[string]string{"KINDEV_TERMINAL_RECORDING": "true", "KINDEV_TERMINAL_RECORDING_RETENTION_DAYS": "7"}, true, true},
		{[]string{"-terminal-recording-retention-days", "0"}, nil, false, false},
		{nil, map[string]string{"KINDEV_TERMINAL_RECORDING_RETENTION_DAYS": "x"}, false, false},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		f := addTerminalFlags(fs, func(k string) string { return c.env[k] })
		if err := fs.Parse(c.args); err != nil {
			t.Fatal(err)
		}
		if *f.record != c.rec || (f.validate() == nil) != c.ok {
			t.Errorf("%v %v: record %v err %v", c.args, c.env, *f.record, f.validate())
		}
	}
}
