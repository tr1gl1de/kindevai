package app

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

// KIN-409: the limits the web sliders of the server policy page, the runner settings and the deploy form are built
// from. web/src/features/ghRunners/limits.contract.test.ts reads testdata/limits.golden.json and fails when the web
// ranges or defaults drift. Change the constants, the golden (go test -update) and web limits.ts together.
type limitsGolden struct {
	Policy struct {
		PercentMin       float64 `json:"percentMin"`
		PercentMax       float64 `json:"percentMax"`
		SecondsMin       int     `json:"secondsMin"`
		SecondsMax       int     `json:"secondsMax"`
		CheckIntervalMin int     `json:"checkIntervalMinWhenEnabled"`
		BytesMin         int64   `json:"bytesMin"`
		BytesMax         int64   `json:"bytesMax"`
		BudgetCPUMax     int64   `json:"budgetCpuMillisMax"`
		BudgetMemoryMin  int64   `json:"budgetMemoryBytesMinWhenSet"`
		BudgetMemoryMax  int64   `json:"budgetMemoryBytesMax"`
	} `json:"policy"`
	Runner struct {
		CPUMillisMin    int64 `json:"cpuMillisMin"`
		CPUMillisMax    int64 `json:"cpuMillisMax"`
		MemoryBytesMin  int64 `json:"memoryBytesMin"`
		MemoryBytesMax  int64 `json:"memoryBytesMax"`
		SwapBytesMin    int64 `json:"swapBytesMin"`
		SwapBytesMax    int64 `json:"swapBytesMax"`
		PriorityMin     int   `json:"priorityMin"`
		PriorityMax     int   `json:"priorityMax"`
		DrainSecMin     int64 `json:"drainTimeoutSecMin"`
		DrainSecMax     int64 `json:"drainTimeoutSecMax"`
		DeployCountMin  int   `json:"deployCountMin"`
		DeployCountMax  int   `json:"deployCountMax"`
		DefaultCPU      int64 `json:"defaultCpuMillis"`
		DefaultMemory   int64 `json:"defaultMemoryBytes"`
		DefaultPriority int   `json:"defaultPriority"`
	} `json:"runner"`
	DefaultPolicy protocol.ResourcePolicy `json:"defaultPolicy"`
}

func currentLimits() limitsGolden {
	var g limitsGolden
	p := &g.Policy
	p.PercentMin, p.PercentMax = 0, 100
	p.SecondsMin, p.SecondsMax, p.CheckIntervalMin = 0, protocol.MaxPolicySeconds, 1
	p.BytesMin, p.BytesMax = 0, protocol.MaxResourceBytes
	p.BudgetCPUMax, p.BudgetMemoryMin, p.BudgetMemoryMax = protocol.MaxCPUMillis, protocol.MinRunnerMemoryBytes, protocol.MaxResourceBytes
	r := &g.Runner
	r.CPUMillisMin, r.CPUMillisMax = 1, protocol.MaxCPUMillis
	r.MemoryBytesMin, r.MemoryBytesMax = protocol.MinRunnerMemoryBytes, protocol.MaxResourceBytes
	r.SwapBytesMin, r.SwapBytesMax = 0, protocol.MaxResourceBytes
	r.PriorityMin, r.PriorityMax = 0, 100
	r.DrainSecMin, r.DrainSecMax = domain.MinDrainTimeoutSec, protocol.MaxDrainTimeoutSec
	r.DeployCountMin, r.DeployCountMax = 1, domain.MaxDeployCount
	r.DefaultCPU, r.DefaultMemory, r.DefaultPriority = DefaultCPUMillis, DefaultMemoryBytes, DefaultPriority
	g.DefaultPolicy = DefaultPolicy()
	return g
}

func TestLimitsGolden(t *testing.T) {
	t.Parallel()
	got, err := json.MarshalIndent(currentLimits(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "limits.golden.json")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("limits changed:\n%s\nwant:\n%s", got, want)
	}
}

// The golden states what validation does: each edge is accepted and a step past it refused.
func TestLimitsGoldenMatchesValidation(t *testing.T) {
	t.Parallel()
	g := currentLimits()
	policy := func(edit func(*protocol.ResourcePolicy)) error {
		p := DefaultPolicy()
		edit(&p)
		return p.Validate()
	}
	policyCases := map[string]struct {
		ok, bad func(*protocol.ResourcePolicy)
	}{
		"percent": {func(p *protocol.ResourcePolicy) { p.Suspend.PSIIOFullAvg60 = g.Policy.PercentMax },
			func(p *protocol.ResourcePolicy) { p.Suspend.PSIIOFullAvg60 = g.Policy.PercentMax + 0.5 }},
		"seconds": {func(p *protocol.ResourcePolicy) { p.CooldownSec = g.Policy.SecondsMax },
			func(p *protocol.ResourcePolicy) { p.CooldownSec = g.Policy.SecondsMax + 1 }},
		"check interval": {func(p *protocol.ResourcePolicy) { p.CheckIntervalSec = g.Policy.CheckIntervalMin },
			func(p *protocol.ResourcePolicy) { p.CheckIntervalSec = g.Policy.CheckIntervalMin - 1 }},
		"bytes": {func(p *protocol.ResourcePolicy) { p.Disk.MinFreeBytes = g.Policy.BytesMax },
			func(p *protocol.ResourcePolicy) { p.Disk.MinFreeBytes = g.Policy.BytesMax + 1 }},
	}
	for name, c := range policyCases {
		if err := policy(c.ok); err != nil {
			t.Errorf("%s: the edge is refused: %v", name, err)
		}
		if err := policy(c.bad); err == nil {
			t.Errorf("%s: a value past the edge is accepted", name)
		}
	}
	budget := func(cpu, mem int64) error {
		return checkBudget(Budget{CPUMillis: cpu, MemoryBytes: mem})
	}
	if budget(g.Policy.BudgetCPUMax, g.Policy.BudgetMemoryMin) != nil || budget(0, g.Policy.BudgetMemoryMax) != nil {
		t.Error("a budget at the edges is refused")
	}
	if budget(g.Policy.BudgetCPUMax+1, 0) == nil || budget(0, g.Policy.BudgetMemoryMin-1) == nil || budget(0, g.Policy.BudgetMemoryMax+1) == nil {
		t.Error("a budget past the edges is accepted")
	}

	runner := func(edit func(*domain.Spec)) error {
		sp := SpecInput{}.spec()
		edit(&sp)
		r, err := domain.NewRunner("a1x9", "n1", domain.Repository{ID: 1, FullName: "o/r"}, sp, "owner", time.Unix(0, 0))
		if err != nil {
			return err
		}
		return checkWire(r)
	}
	rr := g.Runner
	runnerCases := map[string]struct {
		ok, bad func(*domain.Spec)
	}{
		"cpu min": {func(s *domain.Spec) { s.Resources.CPUMillis = rr.CPUMillisMin }, func(s *domain.Spec) { s.Resources.CPUMillis = rr.CPUMillisMin - 1 }},
		"cpu max": {func(s *domain.Spec) { s.Resources.CPUMillis = rr.CPUMillisMax }, func(s *domain.Spec) { s.Resources.CPUMillis = rr.CPUMillisMax + 1 }},
		"memory min": {func(s *domain.Spec) { s.Resources.MemoryBytes = rr.MemoryBytesMin },
			func(s *domain.Spec) { s.Resources.MemoryBytes = rr.MemoryBytesMin - 1 }},
		"memory max": {func(s *domain.Spec) { s.Resources.MemoryBytes = rr.MemoryBytesMax },
			func(s *domain.Spec) { s.Resources.MemoryBytes = rr.MemoryBytesMax + 1 }},
		"swap":     {func(s *domain.Spec) { s.Resources.SwapBytes = rr.SwapBytesMax }, func(s *domain.Spec) { s.Resources.SwapBytes = rr.SwapBytesMin - 1 }},
		"priority": {func(s *domain.Spec) { s.Priority = rr.PriorityMax }, func(s *domain.Spec) { s.Priority = rr.PriorityMax + 1 }},
		"drain":    {func(s *domain.Spec) { s.DrainTimeoutSec = rr.DrainSecMax }, func(s *domain.Spec) { s.DrainTimeoutSec = rr.DrainSecMax + 1 }},
	}
	for name, c := range runnerCases {
		if err := runner(c.ok); err != nil {
			t.Errorf("runner %s: the edge is refused: %v", name, err)
		}
		if err := runner(c.bad); err == nil {
			t.Errorf("runner %s: a value past the edge is accepted", name)
		}
	}
	if rr.DeployCountMax != protocol.MaxWorkloadRunners {
		t.Errorf("deploy count %d, a node runs at most %d runners", rr.DeployCountMax, protocol.MaxWorkloadRunners)
	}
}
