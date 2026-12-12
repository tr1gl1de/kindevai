// Package app samples the runner's host metrics locally and reports them to the Control Plane (KIN-209, KB
// KIN-A-31 §3.6). Sampling (every DefaultInterval) runs whether or not the Control Plane is reachable, so the
// resource governor (KIN-215) reads Latest in-process; Reporter sends runner.metrics about every
// protocol.MetricsIntervalSeconds on links whose runner.authorized granted protocol.GrantMetrics.
package app

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
)

// DefaultInterval is the local sampling cadence (the governor's check interval); DefaultHardwareEvery how often
// the cached hardware inventory is re-read.
const (
	DefaultInterval      = 15 * time.Second
	DefaultHardwareEvery = time.Hour
)

// MaxSampleGap: two readings further apart (a suspend, a paused WSL2 VM, a clock jump) give no sample; the later
// one starts afresh.
const MaxSampleGap = time.Hour

// Source reads the node (adapters/procfs).
type Source interface {
	Read() domain.Raw
	Hardware() domain.Hardware
}

// Collector keeps the latest sample of the node. Run drives it; Sample is one cycle.
type Collector struct {
	Source        Source
	Interval      time.Duration // default DefaultInterval
	HardwareEvery time.Duration // default DefaultHardwareEvery
	Now           func() time.Time

	// tick starts the ticker (default time.NewTicker); tests drive it by hand.
	tick func(d time.Duration) (c <-chan time.Time, stop func())

	mu     sync.Mutex
	prev   *domain.Raw
	latest *domain.Sample
	hw     *domain.Hardware
	hwAt   time.Time
}

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Run samples at once and every Interval until ctx ends.
func (c *Collector) Run(ctx context.Context) error {
	every := c.Interval
	if every <= 0 {
		every = DefaultInterval
	}
	ch, stop := ticker(c.tick, every)
	defer stop()
	for {
		c.Sample()
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		}
	}
}

// Sample reads the node once, computes the sample against the previous reading and refreshes the hardware
// inventory when it is due.
func (c *Collector) Sample() {
	raw := c.Source.Read()
	c.mu.Lock()
	due := c.hw == nil || c.now().Sub(c.hwAt) >= c.hardwareEvery()
	c.mu.Unlock()
	var hw domain.Hardware
	if due {
		hw = c.Source.Hardware()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if due {
		c.hw, c.hwAt = &hw, c.now()
	}
	if c.prev != nil {
		s := domain.Compute(*c.prev, raw)
		if s.Interval > 0 && s.Interval <= MaxSampleGap {
			c.latest = &s
		}
	}
	c.prev = &raw
}

// ticker starts tick (a test's hand-driven ticker) or a real one.
func ticker(tick func(time.Duration) (<-chan time.Time, func()), d time.Duration) (<-chan time.Time, func()) {
	if tick != nil {
		return tick(d)
	}
	t := time.NewTicker(d)
	return t.C, t.Stop
}

func (c *Collector) hardwareEvery() time.Duration {
	if c.HardwareEvery > 0 {
		return c.HardwareEvery
	}
	return DefaultHardwareEvery
}

// Latest is the newest sample; ok=false until two readings were taken. Callers judge freshness from Sample.At.
func (c *Collector) Latest() (domain.Sample, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.latest == nil {
		return domain.Sample{}, false
	}
	return *c.latest, true
}

// Metrics is the newest sample as runner.metrics, with the hardware inventory, and when it was taken.
func (c *Collector) Metrics() (protocol.Metrics, time.Time, bool) {
	s, ok := c.Latest()
	if !ok {
		return protocol.Metrics{}, time.Time{}, false
	}
	c.mu.Lock()
	hw := c.hw
	c.mu.Unlock()
	m := toProtocol(s, c.now())
	if hw != nil && *hw != (domain.Hardware{}) {
		mem := hw.MemoryBytes
		if mem < 0 || mem > domain.MaxBytes {
			mem = 0
		}
		m.Hardware = &protocol.Hardware{CPUModel: text(hw.CPUModel, 2*protocol.MaxMetricNameLen),
			Cores: max(hw.Cores, 0), Threads: max(hw.Threads, 0), MemoryBytes: mem,
			Kernel: text(hw.Kernel, protocol.MaxMetricNameLen), CgroupV2: hw.CgroupV2}
	}
	// The Control Plane closes the link on an invalid runner.metrics and the runner would resend it after
	// reconnecting: a sample the contract refuses is never offered (the governor still reads it via Latest).
	if m.Validate() != nil {
		return protocol.Metrics{}, time.Time{}, false
	}
	return m, s.At, true
}

func toProtocol(s domain.Sample, now time.Time) protocol.Metrics {
	m := protocol.Metrics{IntervalSec: max(int(s.Interval.Round(time.Second)/time.Second), 1),
		AgeSeconds: max(int64(now.Sub(s.At)/time.Second), 0)}
	if s.CPUPercent != nil {
		m.CPU = &protocol.CPUMetrics{UsagePercent: *s.CPUPercent, Cores: s.Cores}
	}
	if mm := s.Memory; mm != nil {
		m.Memory = &protocol.MemoryMetrics{TotalBytes: mm.Total, AvailableBytes: mm.Available,
			SwapTotalBytes: mm.SwapTotal, SwapUsedBytes: mm.SwapTotal - mm.SwapFree}
	}
	if p := s.Pressure; p != nil {
		m.Pressure = &protocol.PressureMetrics{CPU: psi(p.CPU), Memory: psi(p.Memory), IO: psi(p.IO)}
	}
	for _, f := range s.Filesystems {
		m.Filesystems = append(m.Filesystems, protocol.FilesystemUsage{Mount: f.Mount, TotalBytes: f.Total,
			AvailableBytes: f.Available})
	}
	for _, d := range s.Disks {
		m.Disks = append(m.Disks, protocol.DiskIO{Device: d.Name, ReadBytesPerSec: d.A, WriteBytesPerSec: d.B})
	}
	for _, n := range s.Net {
		m.Network = append(m.Network, protocol.NetIO{Interface: n.Name, RxBytesPerSec: n.A, TxBytesPerSec: n.B})
	}
	m.Workloads, m.AI = usage(s.Workloads), usage(s.AI)
	return m
}

func psi(p *domain.PSI) *protocol.PSI {
	if p == nil {
		return nil
	}
	v := protocol.PSI(*p)
	return &v
}

func usage(s *domain.Slice) *protocol.UsageSlice {
	if s == nil {
		return nil
	}
	v := protocol.UsageSlice(*s)
	return &v
}

// text makes a host-provided string fit the wire: control characters dropped, cut to n bytes on a rune boundary.
func text(v string, n int) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, strings.ToValidUTF8(v, ""))
	for len(v) > n {
		_, size := utf8.DecodeLastRuneInString(v)
		v = v[:len(v)-size]
	}
	return v
}

// Snapshots is what Reporter sends: the newest metrics and when they were sampled (Collector).
type Snapshots interface {
	Metrics() (protocol.Metrics, time.Time, bool)
}

// authorized is the link's runner.authorized (adapters/controlplane).
type authorized interface {
	Authorized() protocol.Authorized
}

// Reporter sends runner.metrics on links that granted it: at once and every Every, only samples not sent on this
// link yet; the hardware inventory rides on the link's first message and whenever it changed. It is
// fire-and-forget: a sample missed while the link is down is not resent.
type Reporter struct {
	Source Snapshots
	Every  time.Duration // default protocol.MetricsIntervalSeconds

	tick func(d time.Duration) (c <-chan time.Time, stop func())
}

var _ connapp.LinkHandler = (*Reporter)(nil)

// Serve reports while the link is up. Without the grant (an older Control Plane closes the link on an unknown
// type) it sends nothing.
func (r *Reporter) Serve(ctx context.Context, c connapp.Conn) error {
	a, ok := c.(authorized)
	if !ok || !protocol.Granted(a.Authorized().Capabilities, protocol.GrantMetrics) {
		return nil
	}
	every := r.Every
	if every <= 0 {
		every = protocol.MetricsIntervalSeconds * time.Second
	}
	ch, stop := ticker(r.tick, every)
	defer stop()
	var sentAt time.Time
	var sentHW *protocol.Hardware
	for {
		if m, at, ok := r.Source.Metrics(); ok && !at.Equal(sentAt) {
			hw := m.Hardware
			if hw != nil && sentHW != nil && *hw == *sentHW {
				m.Hardware = nil
			}
			if err := c.Send(ctx, protocol.TypeMetrics, m); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			sentAt = at
			if hw != nil {
				sentHW = hw
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		}
	}
}

// Handle takes no Control Plane messages: runner.metrics is runner → server only.
func (r *Reporter) Handle(context.Context, connapp.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}
