package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

func cliMissing(clis ...protocol.CLIState) protocol.CLIStatus {
	st := protocol.CLIStatus{Layout: protocol.LayoutUser, Installer: true, CLIs: []protocol.CLIState{
		{Name: "claude", Login: protocol.LoginUnknown}, {Name: "codex", Login: protocol.LoginUnknown}}}
	for _, c := range clis {
		for i := range st.CLIs {
			if st.CLIs[i].Name == c.Name {
				st.CLIs[i] = c
			}
		}
	}
	return st
}

func (e *env) audited(t *testing.T, kind string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_events WHERE kind = ?", kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// KIN-290 AC: Owner only, with a step-up, audited, one at a time; the command carries only the CLI's id.
func TestCLIInstallAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	path := "/api/runners/" + id + "/clis/claude/install"
	refused := func(user, path, code string, status int) {
		t.Helper()
		if w := e.do(t, user, "POST", path, nil); w.Code != status || !strings.Contains(w.Body.String(), `"`+code+`"`) {
			t.Fatalf("%s %s = %d %s, want %s", user, path, w.Code, w.Body, code)
		}
	}
	refused("bob", path, "forbidden", http.StatusForbidden)
	refused("owner", "/api/runners/"+id+"/clis/gemini/install", "unknown_cli", http.StatusNotFound)
	refused("owner", "/api/runners/nope/clis/claude/install", "not_found", http.StatusNotFound)
	refused("owner", path, "cli_install_unavailable", http.StatusConflict) // never connected
	e.reports(t, id, "s1", "1.4.0", []string{protocol.CommandAssign}, nil)
	refused("owner", path, "cli_install_unavailable", http.StatusConflict) // an older agent, or --cli-install=off
	e.reports(t, id, "s2", "1.5.0", []string{protocol.CommandAssign, protocol.CommandCLIInstall}, nil)
	refused("owner", path, "runner_offline", http.StatusConflict)
	e.online.Store(id, true)
	e.clis.Record(id, cliMissing(protocol.CLIState{Name: "claude", Installed: true, Login: protocol.LoginSignedIn}))
	refused("owner", path, "cli_installed", http.StatusConflict) // the machine owner's is never touched
	e.clis.Record(id, cliMissing())
	refused("owner", path, "step_up_required", http.StatusForbidden)
	if w := e.do(t, "owner", "POST", path, nil); !strings.Contains(w.Body.String(), `"scope":"cli_install:`+id+`"`) {
		t.Fatalf("scope %s", w.Body)
	}
	stepuptest.Covers(t, "POST /api/runners/{id}/clis/{cli}/install", "cli_install:id")
	if len(e.cmds.kinds) != 0 || e.audited(t, "runners.cli_install_requested") != 0 {
		t.Fatal("a refused request was sent or audited")
	}

	e.stepUps.Add(1)
	w := e.do(t, "owner", "POST", path, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("install = %d %s", w.Code, w.Body)
	}
	v := decode[CLIInstallView](t, w)
	if v.CLI != "claude" || v.Phase != "queued" || v.RequestID == "" {
		t.Fatalf("view %+v", v)
	}
	if body, ok := e.cmds.bodies[0].(protocol.CLIInstall); e.cmds.kinds[0] != protocol.CommandCLIInstall || !ok ||
		body != (protocol.CLIInstall{RequestID: v.RequestID, CLI: "claude"}) {
		t.Fatalf("command %v %+v", e.cmds.kinds, e.cmds.bodies)
	}
	if e.audited(t, "runners.cli_install_requested") != 1 {
		t.Fatal("not audited")
	}
	refused("owner", path, "cli_install_running", http.StatusConflict)
	refused("owner", "/api/runners/"+id+"/clis/codex/install", "cli_install_running", http.StatusConflict)

	get := func() RunnerView { return decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)) }
	report := func(s protocol.CLIInstallState, st protocol.CLIStatus) { // as the gateway does
		t.Helper()
		if err := e.installs.Observe(t.Context(), id, s); err != nil {
			t.Fatal(err)
		}
		st.Install = &s
		e.clis.Record(id, st)
	}
	state := protocol.CLIInstallState{RequestID: v.RequestID, CLI: "claude", Phase: protocol.InstallDownloading, Percent: 42, Version: "2.1.400"}
	report(state, cliMissing())
	if i := get().CLIInstall; i == nil || i.Phase != "downloading" || i.Percent != 42 || i.Version != "2.1.400" || i.FinishedAt != nil {
		t.Fatalf("progress %+v", i)
	}
	// An outcome nobody asked for changes nothing.
	for _, s := range []protocol.CLIInstallState{{RequestID: "forged", CLI: "claude", Phase: protocol.InstallInstalled, Version: "2.1.400"},
		{RequestID: v.RequestID, CLI: "codex", Phase: protocol.InstallInstalled, Version: "2.1.400"}} {
		if err := e.installs.Observe(t.Context(), id, s); err != nil || e.audited(t, "runners.cli_install_result") != 0 {
			t.Fatalf("%+v: %v", s, err)
		}
	}
	state.Phase, state.Percent = protocol.InstallInstalled, 0
	for range 2 { // the runner repeats its last outcome with every report
		report(state, cliMissing(protocol.CLIState{Name: "claude", Installed: true, Managed: true, Login: protocol.LoginSignedOut}))
	}
	if n := e.audited(t, "runners.cli_install_result"); n != 1 {
		t.Fatalf("%d outcomes audited", n)
	}
	rv := get()
	if i := rv.CLIInstall; i == nil || i.Phase != "installed" || i.FinishedAt == nil {
		t.Fatalf("outcome %+v", i)
	}
	// The next step is to sign in; the runner's own copy can be updated.
	c := cliByName(t, rv, "claude")
	if !c.Managed || !c.Installable || c.Install != nil || c.SignIn == nil ||
		c.SignIn.Options[0].Commands[0] != "~/.local/share/kindevai-clis/bin/claude setup-token" {
		t.Fatalf("installed %+v", c)
	}
	refused("owner", path, "step_up_required", http.StatusForbidden)
}

// KIN-290 AC: without the capability there is only the command to run by hand.
func TestCLIInstallByHand(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	get := func() CLIStatusView {
		return cliByName(t, decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)), "codex")
	}
	e.reports(t, id, "s1", "1.4.0", []string{protocol.CommandAssign}, nil) // an older agent
	if c := get(); c.Installable || c.Install == nil || c.Install.Exact || c.Install.Command != "npm install -g @openai/codex" {
		t.Fatalf("older agent %+v %+v", c, c.Install)
	}
	e.clis.Record(id, cliMissing()) // --cli-install=off
	if c := get(); c.Installable || c.Install == nil || c.Install.Command != "~/.local/bin/ai-runner cli-install codex" {
		t.Fatalf("turned off %+v %+v", c, c.Install)
	}
	e.reports(t, id, "s2", "1.5.0", []string{protocol.CommandCLIInstall}, nil)
	if c := get(); !c.Installable || c.Install == nil {
		t.Fatalf("turned on %+v", c)
	}
	e.clis.Record(id, cliMissing(protocol.CLIState{Name: "codex", Login: protocol.LoginUnknown, OutsidePath: true}))
	if c := get(); !c.Installable || !c.OutsidePath { // a copy of the runner's own is possible, the other one stays as it is
		t.Fatalf("outside the PATH %+v", c)
	}
	e.clis.Record(id, cliMissing(protocol.CLIState{Name: "codex", Installed: true, Login: protocol.LoginSignedIn}))
	if c := get(); c.Installable || c.Install != nil {
		t.Fatalf("the owner's own %+v", c)
	}
}

// A runner that never answers does not block the next try for ever.
func TestCLIInstallWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	e.reports(t, id, "s1", "1.5.0", []string{protocol.CommandCLIInstall}, nil)
	e.online.Store(id, true)
	e.stepUps.Add(2)
	path := "/api/runners/" + id + "/clis/codex/install"
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusAccepted {
		t.Fatalf("install = %d %s", w.Code, w.Body)
	}
	later := e.now.Load().Add(domain.CLIInstallWindow)
	e.now.Store(&later)
	i := decode[[]RunnerView](t, e.do(t, "owner", "GET", "/api/runners", nil))[0].CLIInstall
	if i == nil || i.Phase != "failed" || i.Code != protocol.InstallErrNoAnswer {
		t.Fatalf("%+v", i)
	}
	if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusAccepted {
		t.Fatalf("again = %d %s", w.Code, w.Body)
	}
	day := later.Add(domain.CLIInstallShown + time.Minute)
	e.now.Store(&day)
	if i := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)).CLIInstall; i != nil {
		t.Fatalf("shown for ever %+v", i)
	}
}
