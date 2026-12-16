package app_test

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-452 review: a resource policy weakens the machine's protection when it lets more load through before runners
// are suspended or stopped: a suspend or critical threshold raised (or a minimum lowered, or one turned off), the
// governor, automatic suspension or force stop switched off. Tightening, the same policy and the recovery settings
// do not.
func TestPolicyWeakens(t *testing.T) {
	t.Parallel()
	base := app.DefaultPolicy()
	for name, c := range map[string]struct {
		change func(*protocol.ResourcePolicy)
		want   bool
	}{
		"same":                    {func(*protocol.ResourcePolicy) {}, false},
		"cpu suspend raised":      {func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 95 }, true},
		"cpu suspend lowered":     {func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 70 }, false},
		"cpu suspend off":         {func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 0 }, true},
		"memory suspend lowered":  {func(p *protocol.ResourcePolicy) { p.Suspend.MemoryAvailableBelowPercent = 10 }, true},
		"memory suspend raised":   {func(p *protocol.ResourcePolicy) { p.Suspend.MemoryAvailableBelowPercent = 30 }, false},
		"min memory lowered":      {func(p *protocol.ResourcePolicy) { p.Suspend.MinAvailableMemoryBytes = 1 }, true},
		"psi raised":              {func(p *protocol.ResourcePolicy) { p.Suspend.PSIIOFullAvg60 = 60 }, true},
		"sustained longer":        {func(p *protocol.ResourcePolicy) { p.Suspend.SustainedSec = 600 }, true},
		"critical memory lowered": {func(p *protocol.ResourcePolicy) { p.Critical.MemoryAvailableBelowPercent = 2 }, true},
		"critical min memory off": {func(p *protocol.ResourcePolicy) { p.Critical.MinAvailableMemoryBytes = 0 }, true},
		"critical memory raised":  {func(p *protocol.ResourcePolicy) { p.Critical.MemoryAvailableBelowPercent = 10 }, false},
		"disk minimum lowered":    {func(p *protocol.ResourcePolicy) { p.Disk.MinFreeBytes = 1 }, true},
		"governor off":            {func(p *protocol.ResourcePolicy) { p.Enabled = false }, true},
		"auto suspend off":        {func(p *protocol.ResourcePolicy) { p.AutoSuspend = false }, true},
		"recovery changed":        {func(p *protocol.ResourcePolicy) { p.Recovery.CPUBelowPercent = 80 }, false},
		"force stop on":           {func(p *protocol.ResourcePolicy) { p.Critical.ForceStop = true }, false},
	} {
		next := base
		c.change(&next)
		if got := app.PolicyWeakens(base, next); got != c.want {
			t.Errorf("%s: PolicyWeakens = %v, want %v", name, got, c.want)
		}
	}
	strict := base
	strict.Critical.ForceStop = true
	if !app.PolicyWeakens(strict, base) {
		t.Error("force stop switched off must weaken")
	}
}
