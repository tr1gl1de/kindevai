package app

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// The last status of each runner is kept in memory and expires: a runner that went silent (offline, downgraded) is
// unknown again, never signed in for ever.
func TestCLIStatusesKeepTheLastReportUntilItExpires(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	s := &CLIStatuses{Now: func() time.Time { return now }}
	if _, ok := s.Latest("r1"); ok {
		t.Fatal("a status nobody reported")
	}
	out := protocol.CLIStatus{Layout: protocol.LayoutUser, CLIs: []protocol.CLIState{{Name: "claude", Installed: true, Login: protocol.LoginSignedOut}}}
	in := protocol.CLIStatus{Layout: protocol.LayoutUser, CLIs: []protocol.CLIState{{Name: "claude", Installed: true, Login: protocol.LoginSignedIn}}}
	s.Record("r1", out)
	s.Record("r2", out)
	s.Record("r1", in)
	got, ok := s.Latest("r1")
	if !ok || got.Status.CLIs[0].Login != protocol.LoginSignedIn || !got.ReceivedAt.Equal(now) {
		t.Fatalf("%+v %v", got, ok)
	}
	if got, _ := s.Latest("r2"); got.Status.CLIs[0].Login != protocol.LoginSignedOut {
		t.Fatalf("another runner's status: %+v", got)
	}
	now = now.Add(CLIStatusTTL + time.Second)
	if _, ok := s.Latest("r1"); ok {
		t.Fatal("an expired status is served")
	}
	s.Record("r3", in)
	if len(s.last) != 1 {
		t.Fatalf("expired statuses are kept: %d", len(s.last))
	}
}
