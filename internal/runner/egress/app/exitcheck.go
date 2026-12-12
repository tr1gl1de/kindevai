package app

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/domain"
)

// The egress address check (KIN-289, KB KIN-A-22): outside strict egress an AI CLI uses the machine's own network, so
// its VPN or proxy is the operator's business; the runner only starts a CLI while the public address it would leave
// from is one the Owner confirmed, checks again while it runs, and reports what it measured. It guards against a VPN
// that is off or dropped. It does not confine the CLI: only strict egress does.

// Exit is one way out of the machine: what Measure follows to see the address a CLI's traffic leaves from.
type Exit struct {
	CLIs       []string               // who leaves this way
	Proxy      *url.URL               // the proxy the CLI uses; nil: the system's routes (a VPN included)
	Upstream   *protocol.NetworkProxy // strict egress: the profile's proxy, instead of Proxy
	Diagnostic string                 // the profile's endpoint; "": the default
	Hosts      []string               // the CLIs' providers
}

// CLIExit is how one AI CLI leaves the machine, as its configuration says (session adapters/cliagent).
type CLIExit struct {
	CLI   string
	Proxy *url.URL
	Hosts []string
}

// CodeProxyConfig: an exit that cannot be measured because the CLI's own proxy configuration is unusable.
const CodeProxyConfig = "proxy_config"

// ExitError says why no AI CLI may start (a protocol.Egress… code). It names no address: the reason is stored with the
// task, which more people see than the runner's page with both addresses.
type ExitError struct{ Code string }

func (e *ExitError) Error() string {
	why := map[string]string{
		protocol.EgressIPMismatch:   "this machine's public IPv4 is not the one confirmed for the runner (is its VPN or proxy on?)",
		protocol.EgressIPUnverified: "this machine's public IPv4 could not be determined",
		protocol.EgressIPv6Open:     "traffic also leaves this machine over IPv6, from an address that is not confirmed",
		protocol.EgressIPNotSet:     "the check is on, but no public IPv4 is set for the runner",
		protocol.EgressUndecided:    "nobody confirmed the runner's public IPv4 or chose to skip the check",
	}[e.Code]
	return fmt.Sprintf("%s: %s; the runner's page shows the expected and the current address", e.Code, why)
}

// Defaults of ExitCheck.
const (
	DefaultExitPoll   = 5 * time.Second // a changed local address or configuration is noticed within this
	DefaultExitEvery  = time.Minute     // a running CLI's address is measured at least this often; also a failing runner's
	DefaultExitIdle   = 5 * time.Minute // a passing runner's
	exitMeasureBudget = 40 * time.Second
)

// ExitCheck verifies, watches and reports the public address of the AI CLIs.
type ExitCheck struct {
	Config func() (protocol.ConfigUpdate, bool, error)
	// Exit says how a CLI leaves the machine now; CLIs are the ones to report.
	Exit    func(cli string) (CLIExit, error)
	CLIs    []string
	Measure func(ctx context.Context, e Exit) protocol.EgressRoute
	// Source identifies the local network (its source address): it changes when a VPN goes up or down. nil: the system's.
	Source func() string
	Logger *slog.Logger

	Poll, Every, Idle time.Duration // defaults above
	Retry             time.Duration // before the second try of an undetermined address at a start; default 2s

	once    sync.Once
	recheck chan struct{}

	mu   sync.Mutex
	last *protocol.EgressStatus // the last report, kept across links
	key  string
	at   time.Time
}

func (c *ExitCheck) init() {
	c.once.Do(func() {
		c.recheck = make(chan struct{}, 1)
		if c.Source == nil {
			c.Source = func() string {
				return SourceAddress("udp4", "1.1.1.1:443") + " " + SourceAddress("udp6", "[2001:4860:4860::8888]:443")
			}
		}
		if c.Logger == nil {
			c.Logger = slog.New(slog.DiscardHandler)
		}
		for d, def := range map[*time.Duration]time.Duration{&c.Poll: DefaultExitPoll, &c.Every: DefaultExitEvery,
			&c.Idle: DefaultExitIdle, &c.Retry: 2 * time.Second} {
			if *d <= 0 {
				*d = def
			}
		}
	})
}

// SourceAddress is the local address the system would use towards addr, "" without a route. No packet is sent.
func SourceAddress(network, addr string) string {
	c, err := (&net.Dialer{}).DialContext(context.Background(), network, addr)
	if err != nil {
		return ""
	}
	defer func() { _ = c.Close() }()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return a.IP.String()
	}
	return ""
}

// Recheck measures and reports soon (the Owner asked, or the configuration changed).
func (c *ExitCheck) Recheck() {
	c.init()
	select {
	case c.recheck <- struct{}{}:
	default:
	}
}

func skipped(mode string) bool { return mode == "" || mode == protocol.IPCheckSkip }

// Verify reports whether the AI CLI cli may start for project now: nil, or an *ExitError. It measures afresh every
// time; an undetermined address gets one more try.
func (c *ExitCheck) Verify(ctx context.Context, project, cli string) error {
	c.init()
	ctx, cancel := context.WithTimeout(ctx, exitMeasureBudget)
	defer cancel()
	code := c.check(ctx, project, cli)
	if code == protocol.EgressIPUnverified {
		select {
		case <-ctx.Done():
		case <-time.After(c.Retry):
			code = c.check(ctx, project, cli)
		}
	}
	if code == "" {
		return nil
	}
	c.Recheck() // the Owner sees the state the CLI was refused for
	return &ExitError{Code: code}
}

// check is one measurement of cli's way out against what project's profile requires: "" when the CLI may run.
func (c *ExitCheck) check(ctx context.Context, project, cli string) string {
	cu, ok, err := c.Config()
	if err != nil || !ok {
		// Nothing proves that the check is off: no start (fail closed). A running CLI gets the tolerance of an undetermined
		// address, so one failed read of the file does not end it.
		return protocol.EgressIPUnverified
	}
	if skipped(cu.Network.IPCheck) {
		return ""
	}
	if cu.Network.IPCheck != protocol.IPCheckOn {
		return protocol.EgressUndecided
	}
	p := ProfileFor(cu.Network, project, cli)
	if len(p.RequireIPv4) == 0 {
		return protocol.EgressIPNotSet
	}
	x, err := c.Exit(cli)
	if err != nil {
		return protocol.EgressIPUnverified
	}
	return protocol.EgressVerdict(p, c.Measure(ctx, Exit{CLIs: []string{cli}, Proxy: x.Proxy, Hosts: x.Hosts, Diagnostic: p.DiagnosticURL}))
}

// StrictReady is the check of a strict attempt, whose sandbox compares the address itself: the decision is taken and
// the profile names an address to compare.
func (c *ExitCheck) StrictReady(project, cli string) error {
	if c == nil {
		return &ExitError{Code: protocol.EgressUndecided}
	}
	cu, ok, err := c.Config()
	switch {
	case err != nil || !ok:
		return &ExitError{Code: protocol.EgressUndecided}
	case skipped(cu.Network.IPCheck):
		return nil
	case cu.Network.IPCheck != protocol.IPCheckOn:
		return &ExitError{Code: protocol.EgressUndecided}
	case ProfileFor(cu.Network, project, cli).ExpectedIPv4 == "":
		return &ExitError{Code: protocol.EgressIPNotSet}
	}
	return nil
}

// Watch checks again while cli runs for project and returns why it must stop, or "" once ctx ended. It measures every
// Every and as soon as the local network or the configuration changed (now: also at once, for an adopted attempt). Another
// address stops the CLI at once, an undetermined one after domain.MonitorFailures in a row, as in strict egress.
func (c *ExitCheck) Watch(ctx context.Context, project, cli string, now bool) string {
	c.init()
	key, at := c.state(), time.Now()
	if now {
		at = time.Time{}
	}
	failures := 0
	t := time.NewTicker(min(c.Poll, c.Every))
	defer t.Stop()
	for {
		if k := c.state(); k != key || time.Since(at) >= c.Every {
			key, at = k, time.Now()
			mctx, cancel := context.WithTimeout(ctx, exitMeasureBudget)
			code := c.check(mctx, project, cli)
			cancel()
			if ctx.Err() != nil {
				return ""
			}
			switch code {
			case "":
				failures = 0
			case protocol.EgressIPUnverified:
				if failures++; failures < domain.MonitorFailures {
					break
				}
				fallthrough
			default:
				c.Recheck()
				return (&ExitError{Code: code}).Error()
			}
		}
		select {
		case <-ctx.Done():
			return ""
		case <-t.C:
		}
	}
}

// state changes with the local network and with the delivered configuration.
func (c *ExitCheck) state() string {
	cu, _, _ := c.Config()
	return fmt.Sprintf("%s %s %d", c.Source(), cu.Network.IPCheck, cu.Revision)
}

var _ connapp.LinkHandler = (*ExitCheck)(nil)

// Serve reports the measured addresses while the link is up, when the Control Plane granted it: on connect, on a change,
// when asked, and at least every Idle (Every while the check fails). A runner whose check is skipped measures only once
// per process and on request, so that it does not call the diagnostic endpoint for nothing.
func (c *ExitCheck) Serve(ctx context.Context, conn connapp.Conn) error {
	a, ok := conn.(interface{ Authorized() protocol.Authorized })
	if !ok || !protocol.Granted(a.Authorized().Capabilities, protocol.GrantEgressStatus) {
		return nil
	}
	c.init()
	t := time.NewTicker(c.Poll)
	defer t.Stop()
	for first, asked := true, false; ; first = false {
		st, fresh := c.status(ctx, asked)
		if ctx.Err() != nil {
			return nil
		}
		if st != nil && (first || fresh) {
			if err := conn.Send(ctx, protocol.TypeEgressStatus, *st); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-c.recheck:
			asked = true
		case <-t.C:
			asked = false
		}
	}
}

// Handle takes no messages: the Control Plane asks with the command egress.check.
func (*ExitCheck) Handle(context.Context, connapp.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}

// status is the current report, measured again when it is due or asked; nil before the first configuration.
func (c *ExitCheck) status(ctx context.Context, asked bool) (st *protocol.EgressStatus, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cu, ok, err := c.Config()
	if err != nil || !ok {
		return nil, false
	}
	mode, key := cu.Network.IPCheck, c.state()
	p := cu.Network.Default
	if c.last != nil && !asked {
		every := c.Idle
		for _, r := range c.last.Routes {
			if mode == protocol.IPCheckOn && p.Enforcement != domain.EnforcementStrict && protocol.EgressVerdict(p, r) != "" {
				every = c.Every
			}
		}
		if key == c.key && (skipped(mode) || time.Since(c.at) < every) {
			return c.last, false
		}
	}
	mctx, cancel := context.WithTimeout(ctx, exitMeasureBudget)
	defer cancel()
	s := protocol.EgressStatus{Check: mode, Routes: c.Routes(mctx, p)}
	if ctx.Err() == nil {
		c.last, c.key, c.at = &s, key, time.Now()
	}
	return &s, true
}

// Routes measures every distinct way out of the CLIs for the runner's default profile.
func (c *ExitCheck) Routes(ctx context.Context, p protocol.NetworkProfile) []protocol.EgressRoute {
	if p.Enforcement == domain.EnforcementStrict {
		return []protocol.EgressRoute{c.Measure(ctx, Exit{CLIs: c.CLIs, Upstream: p.Proxy, Diagnostic: p.DiagnosticURL})}
	}
	var exits []Exit
	var bad []string
	for _, cli := range c.CLIs {
		x, err := c.Exit(cli)
		if err != nil {
			bad = append(bad, cli)
			continue
		}
		found := false
		for i := range exits {
			if same(exits[i].Proxy, x.Proxy) {
				exits[i].CLIs, exits[i].Hosts, found = append(exits[i].CLIs, cli), append(exits[i].Hosts, x.Hosts...), true
			}
		}
		if !found {
			exits = append(exits, Exit{CLIs: []string{cli}, Proxy: x.Proxy, Hosts: x.Hosts, Diagnostic: p.DiagnosticURL})
		}
	}
	out := make([]protocol.EgressRoute, 0, len(exits)+1)
	for _, e := range exits {
		out = append(out, c.Measure(ctx, e))
	}
	if len(bad) > 0 {
		out = append(out, protocol.EgressRoute{CLIs: bad, Code: CodeProxyConfig})
	}
	return out
}

func same(a, b *url.URL) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.String() == b.String()
}
