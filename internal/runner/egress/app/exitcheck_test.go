package app_test

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/app"
)

// machine is a fake machine: its address, its local network and the delivered decision, changed under the lock.
type machine struct {
	mu       sync.Mutex
	route    protocol.EgressRoute
	source   string
	cu       protocol.ConfigUpdate
	measured int
}

func (m *machine) set(fn func(m *machine)) { m.mu.Lock(); defer m.mu.Unlock(); fn(m) }
func (m *machine) count() int              { m.mu.Lock(); defer m.mu.Unlock(); return m.measured }

func newMachine(ip string) (*machine, *app.ExitCheck) {
	m := &machine{route: protocol.EgressRoute{IPv4: ip}, source: "wg0"}
	m.cu.Network = protocol.NetworkConfig{IPCheck: protocol.IPCheckOn, Default: protocol.NetworkProfile{RequireIPv4: []string{"203.0.113.7"}}}
	return m, &app.ExitCheck{CLIs: []string{"claude", "codex"},
		Config: func() (protocol.ConfigUpdate, bool, error) { m.mu.Lock(); defer m.mu.Unlock(); return m.cu, true, nil },
		Exit:   func(cli string) (app.CLIExit, error) { return app.CLIExit{CLI: cli}, nil },
		Source: func() string { m.mu.Lock(); defer m.mu.Unlock(); return m.source },
		Measure: func(_ context.Context, e app.Exit) protocol.EgressRoute {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.measured++
			r := m.route
			r.CLIs = e.CLIs
			return r
		}}
}

func TestVerifyTriesAnUndeterminedAddressTwice(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, c := newMachine("")
		if err := c.Verify(t.Context(), "p", "claude"); err == nil || !strings.Contains(err.Error(), protocol.EgressIPUnverified) || m.count() != 2 {
			t.Fatalf("%v after %d measurements", err, m.count())
		}
		m.set(func(m *machine) { m.route.IPv4 = "203.0.113.7" })
		if err := c.Verify(t.Context(), "p", "claude"); err != nil {
			t.Fatal(err)
		}
		m.set(func(m *machine) { m.route.IPv6 = "2001:db8::1" })
		if err := c.Verify(t.Context(), "p", "claude"); err == nil || !strings.Contains(err.Error(), protocol.EgressIPv6Open) {
			t.Fatalf("an open IPv6 way out: %v", err)
		}
	})
}

// AC 3: the window. A dropped VPN changes the local address and is seen within Poll, any other change within Every.
func TestWatchWindow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(m *machine)
		within time.Duration
	}{
		"VPN on this machine drops": {func(m *machine) { m.source, m.route.IPv4 = "eth0", "198.51.100.1" }, app.DefaultExitPoll},
		"VPN on the router drops":   {func(m *machine) { m.route.IPv4 = "198.51.100.1" }, app.DefaultExitEvery},
		"the skip is lifted":        {func(m *machine) { m.cu.Network.IPCheck, m.cu.Revision = protocol.IPCheckUndecided, 2 }, app.DefaultExitPoll},
		"address undetermined":      {func(m *machine) { m.route.IPv4 = "" }, 2 * app.DefaultExitEvery},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				m, check := newMachine("203.0.113.7")
				got := make(chan string, 1)
				go func() { got <- check.Watch(t.Context(), "p", "claude", false) }()
				time.Sleep(10*time.Minute + time.Second)
				synctest.Wait()
				if len(got) != 0 {
					t.Fatalf("stopped while nothing changed: %s", <-got)
				}
				start := time.Now()
				m.set(c.change)
				if why := <-got; why == "" || time.Since(start) > c.within+app.DefaultExitPoll {
					t.Fatalf("stopped after %s: %q", time.Since(start), why)
				}
			})
		})
	}
}

// A configuration that cannot be read refuses a start; a running CLI survives one failed read.
func TestUnreadableConfiguration(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, c := newMachine("203.0.113.7")
		good := c.Config
		var broken atomic.Bool
		broken.Store(true)
		c.Config = func() (protocol.ConfigUpdate, bool, error) {
			if broken.Load() {
				return protocol.ConfigUpdate{}, false, context.DeadlineExceeded
			}
			return good()
		}
		if err := c.Verify(t.Context(), "p", "claude"); err == nil || m.count() != 0 {
			t.Fatalf("a start without a configuration: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		got := make(chan string, 1)
		go func() { got <- c.Watch(ctx, "p", "claude", true) }()
		time.Sleep(time.Second)
		broken.Store(false)
		time.Sleep(time.Hour)
		cancel()
		if why := <-got; why != "" {
			t.Fatalf("stopped: %s", why)
		}
	})
}

func TestWatchSurvivesOneFailedMeasurement(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, c := newMachine("203.0.113.7")
		ctx, cancel := context.WithCancel(t.Context())
		got := make(chan string, 1)
		go func() { got <- c.Watch(ctx, "p", "claude", true) }()
		time.Sleep(time.Second)
		m.set(func(m *machine) { m.route.IPv4 = "" })
		time.Sleep(app.DefaultExitEvery + app.DefaultExitPoll)
		m.set(func(m *machine) { m.route.IPv4 = "203.0.113.7" })
		time.Sleep(time.Hour)
		cancel()
		if why := <-got; why != "" {
			t.Fatalf("stopped: %s", why)
		}
	})
}

type link struct {
	connapp.Conn
	grants []string
	mu     sync.Mutex
	sent   []protocol.EgressStatus
}

func (l *link) Authorized() protocol.Authorized { return protocol.Authorized{Capabilities: l.grants} }
func (l *link) Send(_ context.Context, _ string, p any) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent = append(l.sent, p.(protocol.EgressStatus))
	return nil
}
func (l *link) count() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.sent) }

// AC 4, 10: the state is reported on connect, on a change and when asked, only with the grant.
func TestServeReports(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m, c := newMachine("203.0.113.7")
		if err := c.Serve(t.Context(), &link{}); err != nil || m.count() != 0 {
			t.Fatalf("without the grant: %v, %d measurements", err, m.count())
		}
		ctx, cancel := context.WithCancel(t.Context())
		l := &link{grants: []string{protocol.GrantEgressStatus}}
		done := make(chan error, 1)
		go func() { done <- c.Serve(ctx, l) }()
		time.Sleep(time.Second)
		if l.count() != 1 || l.sent[0].Check != protocol.IPCheckOn || !slices.Equal(l.sent[0].Routes[0].CLIs, []string{"claude", "codex"}) {
			t.Fatalf("on connect: %+v", l.sent)
		}
		m.set(func(m *machine) { m.source = "eth0" })
		time.Sleep(app.DefaultExitPoll)
		c.Recheck()
		time.Sleep(time.Second)
		if l.count() != 3 {
			t.Fatalf("after a network change and a request: %d reports", l.count())
		}
		m.set(func(m *machine) { m.cu.Network.IPCheck, m.cu.Revision = protocol.IPCheckSkip, 2 })
		time.Sleep(app.DefaultExitPoll)
		n := m.count()
		time.Sleep(24 * time.Hour)
		if m.count() != n {
			t.Fatalf("a skipped runner measured %d more times in a day", m.count()-n)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// CLIs with different proxies are measured apart; one whose proxy cannot be told is reported so.
func TestRoutesPerProxy(t *testing.T) {
	t.Parallel()
	_, c := newMachine("203.0.113.7")
	c.CLIs = []string{"claude", "codex", "zcode"}
	c.Exit = func(cli string) (app.CLIExit, error) {
		switch cli {
		case "claude":
			return app.CLIExit{CLI: cli, Proxy: &url.URL{Scheme: "http", Host: "p.example:1"}}, nil
		case "zcode":
			return app.CLIExit{}, context.Canceled
		}
		return app.CLIExit{CLI: cli}, nil
	}
	got := c.Routes(t.Context(), protocol.NetworkProfile{})
	if len(got) != 3 || got[0].CLIs[0] != "claude" || got[1].CLIs[0] != "codex" || got[2].Code != app.CodeProxyConfig {
		t.Fatalf("routes = %+v", got)
	}
}
