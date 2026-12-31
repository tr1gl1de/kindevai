package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/configstore"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/httpprobe"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/nsbox"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/journal"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// networkConfigPath is where the Control Plane's network configuration is kept (0600: it holds proxy passwords).
func networkConfigPath(d *datadir.Dir) string {
	return filepath.Join(d.Path(), "network", "config.json")
}

// networkAgent handles runner.config.update and network.test (KIN-30).
func networkAgent(d *datadir.Dir, logger *slog.Logger) *egress.Agent {
	return &egress.Agent{Store: configstore.File{Path: networkConfigPath(d)}, Prober: &httpprobe.Prober{}, Logger: logger}
}

// withNetwork routes network commands to the agent and everything else to next.
func withNetwork(a *egress.Agent, next app.CommandFunc) app.CommandFunc {
	return func(ctx context.Context, c protocol.Command) error {
		if err := a.Command(ctx, c); !errors.Is(err, egress.ErrNotNetworkCommand) {
			return err
		}
		return next(ctx, c)
	}
}

// networkLink sends Test Network results on every authorized link.
type networkLink struct{ a *egress.Agent }

var _ app.LinkHandler = networkLink{}

func (n networkLink) Serve(ctx context.Context, c app.Conn) error { return n.a.Serve(ctx, c) }

func (networkLink) Handle(context.Context, app.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}

// testNetwork runs the preflight locally with the runner's default network profile, as delivered by the Control
// Plane (works while the daemon runs).
func testNetwork(ctx context.Context, args []string, e *env) error {
	fs, dataDir := flags("test-network", e)
	home := cliHomeFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := datadir.Inspect(*dataDir)
	if err != nil {
		return err
	}
	cu, ok, err := configstore.File{Path: networkConfigPath(d)}.Load()
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(e.stdout, "no network configuration received from the Control Plane yet; testing a direct connection")
		cu.Network.Default = protocol.NetworkProfile{Enforcement: "off", DNS: "system", DiagnosticURL: "https://api64.ipify.org"}
	}
	r := (&httpprobe.Prober{}).Probe(ctx, cu.Network.Default, cu.Network.Endpoints)
	printNetworkResult(e.stdout, cu.Network.Default, r)
	printExits(ctx, e, cu.Network, *home)
	if exe, err := os.Executable(); err == nil {
		printStrictEgress(ctx, e.stdout, strictEgress(d, exe, slog.New(slog.DiscardHandler)))
	}
	if !r.OK {
		return fmt.Errorf("network test failed: %s", r.Code)
	}
	return nil
}

// printExits shows the operator the public address each AI CLI leaves from outside strict egress and whether it is an
// allowed one (KIN-289). The proxy variables are this shell's, which may differ from the service's.
func printExits(ctx context.Context, e *env, n protocol.NetworkConfig, cliHomeDir string) {
	if n.Default.Enforcement == "strict" {
		return // measured through the proxy above
	}
	home := cliHomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	c := exitCheck(cliAgents(home, exec.LookPath), nil, nil)
	check := n.IPCheck
	if check == "" {
		check = "not set"
	}
	fmt.Fprintf(e.stdout, "IPv4 check:  %s (required %s; proxy variables of this shell)\n", check, orDash(strings.Join(n.Default.RequireIPv4, " and ")))
	for _, r := range c.Routes(ctx, n.Default) {
		v := "ok"
		if code := protocol.EgressVerdict(n.Default, r); code != "" {
			v = code
		}
		fmt.Fprintf(e.stdout, "  %-12s IPv4 %s, IPv6 %s: %s\n", strings.Join(r.CLIs, ", "), orDash(r.IPv4), orDash(r.IPv6), v)
	}
}

func printNetworkResult(w io.Writer, p protocol.NetworkProfile, r protocol.NetworkTestResult) {
	proxy := "direct"
	if p.Proxy != nil {
		proxy = fmt.Sprintf("%s://%s:%d", p.Proxy.Scheme, p.Proxy.Host, p.Proxy.Port) // never the credentials
	}
	fmt.Fprintf(w, "profile:     %s (enforcement %s, proxy %s)\n", p.Name, p.Enforcement, proxy)
	fmt.Fprintf(w, "egress IPv4: %s (expected %s)\n", orDash(r.ObservedIPv4), orDash(p.ExpectedIPv4))
	fmt.Fprintf(w, "egress IPv6: %s (expected %s)\n", orDash(r.ObservedIPv6), orDash(p.ExpectedIPv6))
	for _, c := range r.Checks {
		state := "ok"
		if !c.OK {
			state = "FAILED " + c.Code
		}
		fmt.Fprintf(w, "  %-12s %-32s %s (%d ms)\n", c.Name, c.Host, state, c.LatencyMs)
	}
	if r.OK {
		fmt.Fprintln(w, "result:      ok")
	} else {
		fmt.Fprintf(w, "result:      FAILED %s %s\n", r.Code, r.Detail)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// strictEgress wires strict egress (KIN-31): sandboxes are built by re-executing this binary as
// `ai-runner sandbox-exec` in new namespaces, with the profiles the Control Plane delivered.
func strictEgress(d *datadir.Dir, exe string, logger *slog.Logger) *egress.Sandboxes {
	return &egress.Sandboxes{
		Config: configstore.File{Path: networkConfigPath(d)}.Load,
		// SDKDir: an SDK the runner installed for a step is shown in its sandbox read-only (sdk.go)
		Boxes: &nsbox.Manager{Program: exe, Args: []string{"sandbox-exec"}, DataDir: d.Path(), SDKDir: sdkinstall.Dir(d.Path()).Root, Logger: logger,
			InUse: journalledSandboxes(journal.Dir{Path: attemptsDir(d.Path())})},
		Logger: logger,
	}
}

// journalledSandboxes lists the adapter sockets of the attempts in the journal j: a sweep keeps their directories,
// so a restarted runner can reattach them (KIN-100), also when `ai-runner network` runs its self-test meanwhile.
func journalledSandboxes(j journal.Dir) func() ([]string, error) {
	return func() ([]string, error) {
		recs, err := j.List()
		if err != nil {
			return nil, err
		}
		var socks []string
		for _, r := range recs {
			if r.Sandbox != nil && r.Sandbox.Endpoint != "" {
				socks = append(socks, r.Sandbox.Endpoint)
			}
		}
		return socks, nil
	}
}

// confiner gives the session context the egress context's sandboxes. sessions, when set, returns the CLI session
// store of an AI CLI attempt's task, bound into the agent's HOME so a later attempt can resume (KIN-86), and a
// notice for the attempt's output when files were removed to keep the store within its limit (KIN-96).
// quota, when set, measures a task's session store while an attempt uses it (KIN-115): the sandbox of a strict CLI
// attempt with a task reports the store over its quota, and the executor stops the attempt.
type confiner struct {
	s        *egress.Sandboxes
	sessions func(sessiondomain.Assignment) ([]egress.HomeBind, string, error)
	quota    func(project, task string) string
	// requireStrict: the runner runs CI workloads (--ci-workloads, owner decision 3), so its user can reach Docker;
	// an AI attempt runs only inside the strict sandbox, which hides the Docker socket, never on the host.
	requireStrict bool
	// exits holds the Owner's decision about the runner's public address (KIN-289), which a strict attempt needs too.
	exits *egress.ExitCheck
}

// errStrictRequired refuses an attempt outside the strict sandbox on a runner with CI workloads.
var errStrictRequired = errors.New("this runner runs CI workloads (--ci-workloads): AI attempts run only in the " +
	"strict egress sandbox; give the project a strict network profile")

var _ sessionapp.Confiner = confiner{}

// The namespace sandbox launches the session context's processes (Confine and Reattach assert it at run time).
var _ sessionapp.Sandbox = (*nsbox.Box)(nil)

func (c confiner) Confine(ctx context.Context, a sessiondomain.Assignment, dir, workdir string) (sessionapp.Sandbox, error) {
	r := egress.BoxRequest{Dir: dir, Workdir: workdir}
	if a.Readable.Dir != "" {
		r.ReadOnly = []string{a.Readable.Dir}
	}
	if a.CLI() {
		if _, strict, err := c.s.StrictProfile(ctx, a.Project, a.Adapter); err == nil && strict {
			if err := c.exits.StrictReady(a.Project, a.Adapter); err != nil {
				return nil, err
			}
		}
	}
	var notice string
	bound := false
	if c.sessions != nil && a.CLI() {
		// Only a sandboxed run uses the store (on the host the CLI keeps its sessions in its own home).
		if _, strict, err := c.s.StrictProfile(ctx, a.Project, a.Adapter); err == nil && strict {
			binds, n, err := c.sessions(a)
			if err != nil {
				return nil, err
			}
			r.HomeBinds, notice, bound = binds, n, len(binds) > 0
		}
	}
	b, err := c.s.Confine(ctx, a.Project, a.Adapter, r)
	if err == nil && b == nil && c.requireStrict {
		return nil, errStrictRequired
	}
	if err != nil || b == nil {
		return nil, err
	}
	sb, ok := b.(sessionapp.Sandbox)
	if !ok {
		b.Release()
		return nil, errors.New("the sandbox cannot launch processes")
	}
	sb = withNotice(sb, notice)
	if bound {
		sb = c.watched(sb, a.Project, a.Task, a.Adapter)
	}
	return sb, nil
}

// watched makes sb report the session store of task over its quota (KIN-115) when the attempt is an AI CLI's with
// a task and the confiner has a store; sb itself otherwise.
func (c confiner) watched(sb sessionapp.Sandbox, project, task, agent string) sessionapp.Sandbox {
	if c.quota == nil || task == "" || agent == "" {
		return sb
	}
	return quotaSandbox{sb, func() string { return c.quota(project, task) }}
}

type quotaSandbox struct {
	sessionapp.Sandbox
	over func() string
}

var _ sessionapp.Quota = quotaSandbox{}

func (q quotaSandbox) OverQuota() string { return q.over() }

// withNotice puts notice ahead of the sandbox's summary, which the attempt's output shows once it ended; sb itself
// when there is none.
func withNotice(sb sessionapp.Sandbox, notice string) sessionapp.Sandbox {
	if notice == "" {
		return sb
	}
	return noticedSandbox{sb, notice}
}

type noticedSandbox struct {
	sessionapp.Sandbox
	notice string
}

func (n noticedSandbox) Summary() string {
	if s := n.Sandbox.Summary(); s != "" {
		return n.notice + "\n" + s
	}
	return n.notice
}

// Reattach serves the sandbox of an attempt adopted after a restart again (KIN-81), with the profile of its project
// and CLI role.
func (c confiner) Reattach(ctx context.Context, rec sessiondomain.Record, dir string) (sessionapp.Sandbox, error) {
	if rec.Sandbox == nil {
		return nil, errors.New("the attempt has no sandbox")
	}
	b, err := c.s.Reattach(ctx, rec.Project, rec.Sandbox.Role, dir, rec.Sandbox.Endpoint, rec.Sandbox.Profile)
	if err != nil {
		return nil, err
	}
	sb, ok := b.(sessionapp.Sandbox)
	if !ok {
		b.Release()
		return nil, errors.New("the sandbox cannot be monitored")
	}
	return c.watched(sb, rec.Project, rec.Task, rec.Agent), nil // KIN-115: its store is bound since it started
}

// printStrictEgress reports whether this machine can enforce strict egress, and why not.
func printStrictEgress(ctx context.Context, w io.Writer, s *egress.Sandboxes) {
	if ok, why := s.Supported(ctx); ok {
		fmt.Fprintln(w, "strict egress: available (the sandbox self-test verified)")
	} else {
		fmt.Fprintf(w, "strict egress: unavailable: %s\n", why)
	}
}
