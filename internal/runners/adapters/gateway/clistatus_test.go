package gateway

import (
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

func validCLIStatus() protocol.CLIStatus {
	return protocol.CLIStatus{Layout: protocol.LayoutUser, CLIs: []protocol.CLIState{
		{Name: "claude", Installed: true, Version: "2.1.346 (Claude Code)", Login: protocol.LoginSignedOut}}}
}

// Handling runner.cli.status grants cli_status; a Control Plane that predates it grants nothing, so the runner stays
// silent instead of being disconnected for an unknown type.
func TestAuthorizedGrantsCLIStatusOnlyWhenHandled(t *testing.T) {
	t.Parallel()
	e := newEnv(t, opts{messages: CLIStatusMessages(&app.CLIStatuses{Now: time.Now}, nil)})
	e.approve(t)
	if _, a := e.connect(t); !slices.Equal(a.Capabilities, []string{protocol.GrantCLIStatus}) {
		t.Fatalf("authorized %+v", a)
	}
	old := newEnv(t, opts{messages: MetricsMessages(&metricsRec{}, nil)})
	old.approve(t)
	if _, a := old.connect(t); slices.Contains(a.Capabilities, protocol.GrantCLIStatus) {
		t.Fatalf("authorized %+v", a)
	}
}

// The status is optional telemetry: one this Control Plane does not accept (a newer runner's value) is dropped and
// the connection stays.
func TestCLIStatusReachesTheStoreAndInvalidOnesAreDropped(t *testing.T) {
	t.Parallel()
	store := &app.CLIStatuses{Now: time.Now}
	e := newEnv(t, opts{messages: CLIStatusMessages(store, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	bad := validCLIStatus()
	bad.CLIs[0].Login = "expired"
	send(t, c, protocol.TypeCLIStatus, bad)
	send(t, c, protocol.TypeCLIStatus, "not an object")
	send(t, c, protocol.TypeCLIStatus, validCLIStatus()) // the same connection still works
	waitFor(t, "the status", func() bool { _, ok := store.Latest(e.runner); return ok })
	if r, _ := store.Latest(e.runner); r.Status.CLIs[0].Login != protocol.LoginSignedOut {
		t.Fatalf("stored %+v", r)
	}
}
