package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

func cliByName(t *testing.T, v RunnerView, name string) CLIStatusView {
	t.Helper()
	for _, c := range v.CLIs {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %s in %+v", name, v.CLIs)
	return CLIStatusView{}
}

// KIN-281: the runner views carry each AI CLI's sign-in status with the command to sign in on that machine.
func TestRunnerCLIStatusAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	get := func() RunnerView { return decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)) }

	// A runner that never reported (an old one): unknown, with the general command.
	if c := cliByName(t, get(), "claude"); c.Login != protocol.LoginUnknown || c.Installed != nil || c.ReportedAt != nil ||
		c.SignIn == nil || c.SignIn.Exact {
		t.Fatalf("never reported %+v", c)
	}
	// Its capabilities still tell what is installed.
	caps, err := domain.NewCapabilities("linux", "amd64", false, false, []domain.Tool{{Name: "claude", Version: "2.0.1"}}, *e.now.Load())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.tel.Capabilities(t.Context(), id, "s1", caps); err != nil {
		t.Fatal(err)
	}
	if c := cliByName(t, get(), "claude"); c.Installed == nil || !*c.Installed || c.Version != "2.0.1" || c.Login != protocol.LoginUnknown {
		t.Fatalf("old runner %+v", c)
	}
	if c := cliByName(t, get(), "codex"); c.Installed == nil || *c.Installed || c.SignIn != nil {
		t.Fatalf("old runner without codex %+v", c)
	}

	e.clis.Record(id, protocol.CLIStatus{Layout: protocol.LayoutSystem, CLIs: []protocol.CLIState{
		{Name: "claude", Installed: true, Version: "2.1.346 (Claude Code)", Login: protocol.LoginSignedOut},
		{Name: "codex", Installed: true, Version: "codex-cli 0.98.0", Login: protocol.LoginSignedIn}}})
	v := get()
	c := cliByName(t, v, "claude")
	if c.Login != protocol.LoginSignedOut || c.Version != "2.1.346 (Claude Code)" || !c.ReportedAt.Equal(*e.now.Load()) ||
		c.SignIn == nil || !c.SignIn.Exact || len(c.SignIn.Options) != 1 || c.SignIn.Options[0].Method != domain.SignInToken ||
		c.SignIn.Options[0].Commands[1] != "sudo -u kindevai-runner /usr/local/bin/ai-runner cli-login claude --cli-home /var/lib/kindevai-runner-home" {
		t.Fatalf("signed out %+v", c)
	}
	if c := cliByName(t, v, "codex"); c.Login != protocol.LoginSignedIn || c.SignIn != nil {
		t.Fatalf("signed in %+v", c)
	}
	list := decode[[]RunnerView](t, e.do(t, "owner", "GET", "/api/runners", nil))
	if c := cliByName(t, list[0], "claude"); c.Login != protocol.LoginSignedOut {
		t.Fatalf("list %+v", c)
	}
	if w := e.do(t, "bob", "GET", "/api/runners/"+id, nil); w.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", w.Code)
	}

	// KIN-285: a CLI the runner sees but its service cannot use: not installed, and why.
	e.clis.Record(id, protocol.CLIStatus{Layout: protocol.LayoutUser, CLIs: []protocol.CLIState{
		{Name: "claude", Login: protocol.LoginUnknown, OutsidePath: true}, {Name: "codex", Installed: true, Login: protocol.LoginSignedIn}}})
	v = get()
	if c := cliByName(t, v, "claude"); *c.Installed || !c.OutsidePath || c.SignIn != nil {
		t.Fatalf("outside the PATH %+v", c)
	}
	if cliByName(t, v, "codex").OutsidePath {
		t.Fatal("codex is on the PATH")
	}

	later := e.now.Load().Add(time.Hour) // silent since: unknown, not signed in for ever
	e.now.Store(&later)
	if c := cliByName(t, get(), "codex"); c.Login != protocol.LoginUnknown {
		t.Fatalf("expired %+v", c)
	}
}
