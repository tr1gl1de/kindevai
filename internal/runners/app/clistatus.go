package app

import (
	"maps"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// CLIStatusTTL: a runner.cli.status received longer ago (three missed reports) is dropped: unknown again.
const CLIStatusTTL = 3 * protocol.CLIStatusIntervalSeconds * time.Second

// CLIStatusReport is a validated runner.cli.status and when it arrived (the Control Plane's clock).
type CLIStatusReport struct {
	Status     protocol.CLIStatus
	ReceivedAt time.Time
}

// CLIStatuses keeps each runner's last AI CLI sign-in status (KIN-281) in memory: every runner reports again on
// connect, so nothing is stored. It is shown to the Owner and used for nothing else.
type CLIStatuses struct {
	Now func() time.Time

	mu   sync.Mutex
	last map[string]CLIStatusReport // by runner id
}

// Record keeps the validated status st of runnerID and drops the expired ones.
func (c *CLIStatuses) Record(runnerID string, st protocol.CLIStatus) {
	at := c.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		c.last = map[string]CLIStatusReport{}
	}
	maps.DeleteFunc(c.last, func(_ string, r CLIStatusReport) bool { return at.Sub(r.ReceivedAt) > CLIStatusTTL })
	c.last[runnerID] = CLIStatusReport{Status: st, ReceivedAt: at}
}

// Latest is the runner's last status; ok false when it never sent one or it expired.
func (c *CLIStatuses) Latest(runnerID string) (CLIStatusReport, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.last[runnerID]
	if !ok || c.Now().Sub(r.ReceivedAt) > CLIStatusTTL {
		return CLIStatusReport{}, false
	}
	return r, true
}
