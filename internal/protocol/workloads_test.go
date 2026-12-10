package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

const testDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func sampleRunner(id string) WorkloadRunner {
	return WorkloadRunner{
		ID: id, Name: "kdv-node1-" + id, Repository: WorkloadRepository{ID: 123456789, FullName: "octo/app"},
		GitHubRunnerID: 42, Labels: []string{"kindevai", "linux-x64"},
		Image:      "ghcr.io/actions/actions-runner:2.339.0@" + testDigest,
		DockerMode: DockerModeDind, SidecarImage: "docker:28.5-dind@" + testDigest,
		Desired:   DesiredEnabled,
		Resources: WorkloadResources{CPUMillis: 1500, MemoryBytes: 4 << 30, SwapBytes: 0, CPUWeight: 100},
		Priority:  50, DrainTimeoutSec: 3600,
	}
}

func samplePolicy() ResourcePolicy {
	return ResourcePolicy{
		Enabled: true, CheckIntervalSec: 15, CooldownSec: 60, AutoSuspend: true, AutoResume: true,
		Suspend: SuspendThresholds{CPUAbovePercent: 85, MemoryAvailableBelowPercent: 20, MinAvailableMemoryBytes: 1 << 30,
			PSIMemorySomeAvg60: 20, PSIIOFullAvg60: 30, SustainedSec: 120},
		Critical: CriticalThresholds{MemoryAvailableBelowPercent: 5, MinAvailableMemoryBytes: 256 << 20},
		Recovery: RecoveryThresholds{CPUBelowPercent: 50, MemoryAvailableAbovePercent: 30, SustainedSec: 300,
			StartupIntervalSec: 60},
		Disk: DiskThresholds{MinFreeBytes: 10 << 30},
	}
}

func sampleApply() WorkloadsApply {
	r2 := sampleRunner("b7k2")
	r2.DockerMode, r2.SidecarImage, r2.Desired, r2.ManualOff = DockerModeIsolated, "", DesiredDisabled, true
	r2.GitHubRunnerID = 43
	r2.Schedule = &Schedule{Timezone: "Europe/Moscow", Windows: []ScheduleWindow{{Days: []string{"sat", "sun"},
		Start: "22:00", Stop: "06:00"}}}
	return WorkloadsApply{
		Generation: 7, Policy: samplePolicy(), OnBoot: OnBootRespectPolicy,
		Budget:   &WorkloadBudget{CPUMillis: 4000, MemoryBytes: 8 << 30},
		Schedule: &Schedule{Timezone: "UTC", Windows: []ScheduleWindow{{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "08:00", Stop: "20:00"}}},
		Runners:  []WorkloadRunner{sampleRunner("a1x9"), r2},
	}
}

func sampleMetrics() Metrics {
	return Metrics{
		IntervalSec: 15, AgeSeconds: 2,
		CPU:    &CPUMetrics{UsagePercent: 37.5, Cores: 8},
		Memory: &MemoryMetrics{TotalBytes: 16 << 30, AvailableBytes: 9 << 30, SwapTotalBytes: 2 << 30, SwapUsedBytes: 1 << 20},
		Pressure: &PressureMetrics{CPU: &PSI{SomeAvg10: 1.5, SomeAvg60: 0.8},
			Memory: &PSI{SomeAvg10: 0.1, SomeAvg60: 0.05, FullAvg10: 0, FullAvg60: 0}, IO: &PSI{SomeAvg60: 2, FullAvg60: 1}},
		Filesystems: []FilesystemUsage{{Mount: "/", TotalBytes: 100 << 30, AvailableBytes: 40 << 30}},
		Disks:       []DiskIO{{Device: "sda", ReadBytesPerSec: 1024, WriteBytesPerSec: 4096}},
		Network:     []NetIO{{Interface: "eth0", RxBytesPerSec: 2048, TxBytesPerSec: 512}},
		Workloads:   &UsageSlice{CPUPercent: 12.5, MemoryBytes: 2 << 30},
		AI:          &UsageSlice{CPUPercent: 3, MemoryBytes: 512 << 20},
		Hardware: &Hardware{CPUModel: "AMD EPYC 7B13", Cores: 4, Threads: 8, MemoryBytes: 16 << 30,
			Kernel: "6.8.0-49-generic", CgroupV2: true},
	}
}

func sampleStatus() WorkloadsStatus {
	return WorkloadsStatus{
		Generation: 7,
		Runners: []WorkloadRunnerStatus{
			{ID: "a1x9", Actual: ActualBusy, ChangedAt: 1765360800000, GitHubRunnerID: 42,
				Usage: &UsageSlice{CPUPercent: 80, MemoryBytes: 3 << 30}},
			{ID: "b7k2", Actual: ActualSuspended, Reason: ReasonMemoryPressure, ReasonDetail: "MemAvailable 12% < 20% for 120s",
				ChangedAt: 1765360700000},
		},
		Decisions: []GovernorDecision{{ID: "d-000041", At: 1765360700000, RunnerID: "b7k2", Action: DecisionSuspend,
			Reason: ReasonMemoryPressure, Detail: "MemAvailable 12% < 20% for 120s"}},
		Actions: []WorkloadActionResult{{ActionID: "act-1", RunnerID: "a1x9", Result: ActionDone}},
	}
}

func sampleCapabilities() Capabilities {
	return Capabilities{OS: "linux", Arch: "amd64", Tools: []Tool{{Name: "docker", Version: "Docker version 28.5.1"}},
		StrictEgress: true, Workloads: &WorkloadsCapability{Docker: true, DockerVersion: "28.5.1", CgroupV2: true,
			CgroupDriver: CgroupDriverSystemd, PSI: true, StrictSandbox: true,
			Modes: []string{DockerModeDind, DockerModeIsolated}}}
}

// TestWorkloadsGolden pins the wire format of every new message (KIN-208): a renamed field breaks this test, not a
// runner in the field. Run `go test ./internal/protocol -run Golden -update` to rewrite after an intended change.
func TestWorkloadsGolden(t *testing.T) {
	t.Parallel()
	for name, v := range map[string]any{
		"workloads_apply":          sampleApply(),
		"workloads_action":         WorkloadsAction{ActionID: "act-1", RunnerID: "a1x9", Op: OpLogs, TailLines: 200},
		"runner_workloads_status":  sampleStatus(),
		"runner_workloads_logs":    WorkloadsLogs{ActionID: "act-1", RunnerID: "a1x9", Data: "Listening for Jobs\n", Truncated: true},
		"runner_metrics":           sampleMetrics(),
		"workloads_token_request":  WorkloadsTokenRequest{RequestID: "tok-1", RunnerID: "a1x9", Kind: TokenRegistration},
		"workloads_token":          WorkloadsToken{RequestID: "tok-1", Token: "AABBCCDDEEFFGG", ExpiresAt: 1765364400},
		"workloads_labels_request": WorkloadsLabelsRequest{RequestID: "lbl-1", RunnerID: "a1x9", Op: LabelsRemove},
		"workloads_labels_result":  WorkloadsLabelsResult{RequestID: "lbl-1", OK: false, Code: LabelsCodeGitHubUnavailable},
		"capabilities_workloads":   sampleCapabilities(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if v, ok := v.(interface{ Validate() error }); ok {
				if err := v.Validate(); err != nil {
					t.Fatalf("the sample is invalid: %v", err)
				}
			}
			got, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", "workloads", name+".golden.json")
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
				t.Fatalf("wire format changed:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// Every new message fits its channel: a command body below MaxBodyBytes, a fire-and-forget payload below
// MaxMessageBytes, even at the documented maximum counts.
func TestWorkloadsMaximumsFitTheChannel(t *testing.T) {
	t.Parallel()
	a := sampleApply()
	a.Runners = nil
	for i := range MaxWorkloadRunners {
		r := sampleRunner(fmt.Sprintf("r%031d", i))
		r.Name = strings.Repeat("n", MaxRunnerNameLen-4) + fmt.Sprintf("%04d", i)
		r.GitHubRunnerID = int64(1000 + i)
		for len(r.Labels) < MaxRunnerLabels {
			r.Labels = append(r.Labels, fmt.Sprintf("%s%02d", strings.Repeat("l", MaxRunnerLabelLen-2), len(r.Labels)))
		}
		r.Schedule = &Schedule{Timezone: "America/Argentina/Buenos_Aires"}
		for len(r.Schedule.Windows) < MaxScheduleWindows {
			r.Schedule.Windows = append(r.Schedule.Windows, ScheduleWindow{Days: []string{"mon", "tue", "wed", "thu",
				"fri", "sat", "sun"}, Start: "00:00", Stop: "23:59"})
		}
		p := samplePolicy()
		r.Policy = &p
		a.Runners = append(a.Runners, r)
	}
	if err := a.Validate(); err != nil {
		t.Fatalf("a maximal apply is refused: %v", err)
	}
	if b, _ := json.Marshal(a); len(b) > MaxBodyBytes {
		t.Fatalf("a maximal apply is %d bytes > %d", len(b), MaxBodyBytes)
	}

	s := WorkloadsStatus{Generation: 1}
	for i := range MaxWorkloadRunners {
		s.Runners = append(s.Runners, WorkloadRunnerStatus{ID: fmt.Sprintf("r%031d", i), Actual: ActualFailed,
			Reason: ReasonImagePullFailed, ReasonDetail: strings.Repeat("<", MaxReasonDetailLen), ChangedAt: 1,
			GitHubRunnerID: 1 << 40, Usage: &UsageSlice{CPUPercent: 99.99, MemoryBytes: 1 << 40}})
	}
	for i := range MaxStatusDecisions {
		s.Decisions = append(s.Decisions, GovernorDecision{ID: fmt.Sprintf("d%063d", i), At: 1, RunnerID: fmt.Sprintf("r%031d", i),
			Action: DecisionForceStop, Reason: ReasonCPUPressure, Detail: strings.Repeat("<", MaxReasonDetailLen)})
	}
	for i := range MaxStatusActions {
		s.Actions = append(s.Actions, WorkloadActionResult{ActionID: strings.Repeat("a", MaxIDLen-3) + fmt.Sprintf("%03d", i),
			RunnerID: fmt.Sprintf("r%031d", i), Result: ActionFailed, Code: strings.Repeat("c", MaxCodeLen),
			Detail: strings.Repeat("<", MaxReasonDetailLen)})
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("a maximal status is refused: %v", err)
	}
	if b, _ := json.Marshal(Envelope{Type: TypeWorkloadsStatus, Payload: mustJSON(t, s)}); len(b) > MaxMessageBytes {
		t.Fatalf("a maximal status is %d bytes > %d", len(b), MaxMessageBytes)
	}

	m := sampleMetrics()
	m.Filesystems, m.Disks, m.Network = nil, nil, nil
	for i := range MaxMetricsFilesystems {
		m.Filesystems = append(m.Filesystems, FilesystemUsage{Mount: "/" + strings.Repeat("<", MaxMetricNameLen-4) + fmt.Sprintf("%03d", i),
			TotalBytes: 1 << 50, AvailableBytes: 1 << 49})
	}
	for i := range MaxMetricsDevices {
		m.Disks = append(m.Disks, DiskIO{Device: strings.Repeat(">", MaxMetricNameLen-3) + fmt.Sprintf("%03d", i),
			ReadBytesPerSec: 1 << 40, WriteBytesPerSec: 1 << 40})
		m.Network = append(m.Network, NetIO{Interface: strings.Repeat("&", MaxMetricNameLen-3) + fmt.Sprintf("%03d", i),
			RxBytesPerSec: 1 << 40, TxBytesPerSec: 1 << 40})
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("maximal metrics are refused: %v", err)
	}
	if b, _ := json.Marshal(Envelope{Type: TypeMetrics, Payload: mustJSON(t, m)}); len(b) > MaxMessageBytes {
		t.Fatalf("maximal metrics are %d bytes > %d", len(b), MaxMessageBytes)
	}

	l := WorkloadsLogs{ActionID: strings.Repeat("a", MaxIDLen), RunnerID: strings.Repeat("r", MaxWorkloadIDLen),
		Data: strings.Repeat("\x01", MaxLogsBytes)}
	if err := l.Validate(); err != nil {
		t.Fatalf("maximal logs are refused: %v", err)
	}
	if b, _ := json.Marshal(Envelope{Type: TypeWorkloadsLogs, Payload: mustJSON(t, l)}); len(b) > MaxMessageBytes {
		t.Fatalf("maximal logs are %d bytes > %d (worst-case escaping)", len(b), MaxMessageBytes)
	}
}

func expectInvalid(t *testing.T, name string, err error) {
	t.Helper()
	if !errors.Is(err, ErrWorkloadsField) {
		t.Errorf("%s: err = %v, want ErrWorkloadsField", name, err)
	}
}

// generation is monotonic and starts at 1: 0 (or a negative value) is refused, and only a newer generation applies.
func TestApplyGenerationIsPositiveAndMonotonic(t *testing.T) {
	t.Parallel()
	for _, g := range []int64{0, -1} {
		a := sampleApply()
		a.Generation = g
		expectInvalid(t, fmt.Sprintf("generation %d", g), a.Validate())
	}
	a := sampleApply()
	if a.Newer(6) != true || a.Newer(7) || a.Newer(8) {
		t.Fatalf("Newer: generation %d vs applied 6/7/8", a.Generation)
	}
	if ApplyCommandID(7) != "workloads.apply/7" {
		t.Fatalf("command id %q", ApplyCommandID(7))
	}
}

func TestApplyRefusesOutOfBoundsSpecs(t *testing.T) {
	t.Parallel()
	mut := func(f func(a *WorkloadsApply)) error { a := sampleApply(); f(&a); return a.Validate() }
	run := func(f func(r *WorkloadRunner)) error { return mut(func(a *WorkloadsApply) { f(&a.Runners[0]) }) }
	for name, err := range map[string]error{
		"too many runners": mut(func(a *WorkloadsApply) {
			for len(a.Runners) <= MaxWorkloadRunners {
				a.Runners = append(a.Runners, sampleRunner(fmt.Sprintf("x%d", len(a.Runners))))
			}
		}),
		"duplicate runner id":   mut(func(a *WorkloadsApply) { a.Runners[1].ID = a.Runners[0].ID }),
		"duplicate runner name": mut(func(a *WorkloadsApply) { a.Runners[1].Name = a.Runners[0].Name }),
		"unknown on_boot":       mut(func(a *WorkloadsApply) { a.OnBoot = "sometimes" }),
		"negative budget":       mut(func(a *WorkloadsApply) { a.Budget.CPUMillis = -1 }),
		"policy percent > 100":  mut(func(a *WorkloadsApply) { a.Policy.Suspend.CPUAbovePercent = 101 }),
		"policy interval huge":  mut(func(a *WorkloadsApply) { a.Policy.CheckIntervalSec = MaxPolicySeconds + 1 }),
		"recovery below suspend": mut(func(a *WorkloadsApply) {
			a.Policy.Recovery.MemoryAvailableAbovePercent = a.Policy.Suspend.MemoryAvailableBelowPercent - 1
		}),
		"critical above suspend":         mut(func(a *WorkloadsApply) { a.Policy.Critical.MemoryAvailableBelowPercent = 50 }),
		"id with a dash":                 run(func(r *WorkloadRunner) { r.ID = "a-1" }), // would nest the systemd slice
		"id too long":                    run(func(r *WorkloadRunner) { r.ID = strings.Repeat("a", MaxWorkloadIDLen+1) }),
		"empty name":                     run(func(r *WorkloadRunner) { r.Name = "" }),
		"name with space":                run(func(r *WorkloadRunner) { r.Name = "kdv node" }),
		"name too long":                  run(func(r *WorkloadRunner) { r.Name = strings.Repeat("n", MaxRunnerNameLen+1) }),
		"repository id 0":                run(func(r *WorkloadRunner) { r.Repository.ID = 0 }),
		"repository name":                run(func(r *WorkloadRunner) { r.Repository.FullName = "octo" }),
		"repository dot-dot":             run(func(r *WorkloadRunner) { r.Repository.FullName = "octo/.." }),
		"repository dot":                 run(func(r *WorkloadRunner) { r.Repository.FullName = "octo/." }),
		"repository dash":                run(func(r *WorkloadRunner) { r.Repository.FullName = "octo/-x" }),
		"duplicate registration":         mut(func(a *WorkloadsApply) { a.Runners[1].GitHubRunnerID = a.Runners[0].GitHubRunnerID }),
		"policy interval 0 when enabled": mut(func(a *WorkloadsApply) { a.Policy.CheckIntervalSec = 0 }),
		"schedule local tz":              run(func(r *WorkloadRunner) { r.Schedule = &Schedule{Timezone: "Local"} }),
		"schedule unknown tz":            run(func(r *WorkloadRunner) { r.Schedule = &Schedule{Timezone: "Foo/Bar"} }),
		"no labels":                      run(func(r *WorkloadRunner) { r.Labels = nil }),
		"too many labels": run(func(r *WorkloadRunner) {
			for len(r.Labels) <= MaxRunnerLabels {
				r.Labels = append(r.Labels, fmt.Sprintf("l%d", len(r.Labels)))
			}
		}),
		"label with comma":     run(func(r *WorkloadRunner) { r.Labels = []string{"a,b"} }),
		"label too long":       run(func(r *WorkloadRunner) { r.Labels = []string{strings.Repeat("l", MaxRunnerLabelLen+1)} }),
		"duplicate label":      run(func(r *WorkloadRunner) { r.Labels = []string{"x", "X"} }),
		"image without digest": run(func(r *WorkloadRunner) { r.Image = "ghcr.io/actions/actions-runner:2.339.0" }),
		"image latest":         run(func(r *WorkloadRunner) { r.Image = "ghcr.io/actions/actions-runner:latest@" + testDigest }),
		"image short digest":   run(func(r *WorkloadRunner) { r.Image = "ghcr.io/actions/actions-runner@sha256:abcd" }),
		"image shell chars":    run(func(r *WorkloadRunner) { r.Image = "ghcr.io/x;rm -rf /@" + testDigest }),
		"unknown docker mode":  run(func(r *WorkloadRunner) { r.DockerMode = "sysbox" }),
		"dind without sidecar": run(func(r *WorkloadRunner) { r.SidecarImage = "" }),
		"default mode without sidecar": run(func(r *WorkloadRunner) {
			r.DockerMode, r.SidecarImage = "", ""
		}),
		"isolated with sidecar": run(func(r *WorkloadRunner) { r.DockerMode = DockerModeIsolated }),
		"host-socket not trusted": run(func(r *WorkloadRunner) {
			r.DockerMode, r.SidecarImage = DockerModeHostSocket, ""
		}),
		"trusted flag off host-socket": run(func(r *WorkloadRunner) { r.TrustedHostSocket = true }),
		"unknown desired":              run(func(r *WorkloadRunner) { r.Desired = "paused" }),
		"cpu 0":                        run(func(r *WorkloadRunner) { r.Resources.CPUMillis = 0 }),
		"cpu huge":                     run(func(r *WorkloadRunner) { r.Resources.CPUMillis = MaxCPUMillis + 1 }),
		"memory too small":             run(func(r *WorkloadRunner) { r.Resources.MemoryBytes = MinRunnerMemoryBytes - 1 }),
		"negative swap":                run(func(r *WorkloadRunner) { r.Resources.SwapBytes = -1 }),
		"cpu weight 10001":             run(func(r *WorkloadRunner) { r.Resources.CPUWeight = 10001 }),
		"priority 101":                 run(func(r *WorkloadRunner) { r.Priority = 101 }),
		"drain timeout huge":           run(func(r *WorkloadRunner) { r.DrainTimeoutSec = MaxDrainTimeoutSec + 1 }),
		"schedule bad tz":              run(func(r *WorkloadRunner) { r.Schedule = &Schedule{Timezone: "../etc/passwd"} }),
		"schedule bad day": run(func(r *WorkloadRunner) {
			r.Schedule = &Schedule{Timezone: "UTC", Windows: []ScheduleWindow{{Days: []string{"funday"}, Start: "01:00", Stop: "02:00"}}}
		}),
		"schedule bad time": run(func(r *WorkloadRunner) {
			r.Schedule = &Schedule{Timezone: "UTC", Windows: []ScheduleWindow{{Days: []string{"mon"}, Start: "24:00", Stop: "02:00"}}}
		}),
		"schedule empty window": run(func(r *WorkloadRunner) {
			r.Schedule = &Schedule{Timezone: "UTC", Windows: []ScheduleWindow{{Days: []string{"mon"}, Start: "02:00", Stop: "02:00"}}}
		}),
		"schedule too many windows": run(func(r *WorkloadRunner) {
			r.Schedule = &Schedule{Timezone: "UTC"}
			for range MaxScheduleWindows + 1 {
				r.Schedule.Windows = append(r.Schedule.Windows, ScheduleWindow{Days: []string{"mon"}, Start: "01:00", Stop: "02:00"})
			}
		}),
		"runner policy invalid": run(func(r *WorkloadRunner) { p := samplePolicy(); p.CooldownSec = -1; r.Policy = &p }),
	} {
		expectInvalid(t, name, err)
	}
	ok := sampleApply()
	ok.Runners[0].DockerMode, ok.Runners[0].SidecarImage, ok.Runners[0].TrustedHostSocket = DockerModeHostSocket, "", true
	ok.Runners[1].Desired = DesiredRemoved
	ok.Policy = ResourcePolicy{} // governor off: a zero policy is valid
	ok.Runners[1].GitHubRunnerID = 0
	ok.Runners[0].GitHubRunnerID = 0
	if err := ok.Validate(); err != nil {
		t.Fatalf("a trusted host-socket runner and a removed one are valid: %v", err)
	}
	if r := sampleRunner("z"); r.EffectiveDockerMode() != DockerModeDind {
		t.Fatal("the mode")
	}
	if (WorkloadRunner{}).EffectiveDockerMode() != DockerModeDind {
		t.Fatal("dind is the default Docker mode (owner decision 2)")
	}
}

func TestActionValidation(t *testing.T) {
	t.Parallel()
	for _, op := range WorkloadOps {
		a := WorkloadsAction{ActionID: "act-" + op, RunnerID: "a1x9", Op: op}
		if err := a.Validate(); err != nil {
			t.Errorf("%s: %v", op, err)
		}
	}
	for name, a := range map[string]WorkloadsAction{
		"no action id":     {RunnerID: "a1x9", Op: OpStart},
		"action id spaces": {ActionID: "a b", RunnerID: "a1x9", Op: OpStart},
		"bad runner id":    {ActionID: "x", RunnerID: "A-1", Op: OpStart},
		"unknown op":       {ActionID: "x", RunnerID: "a1x9", Op: "exec"},
		"tail on start":    {ActionID: "x", RunnerID: "a1x9", Op: OpStart, TailLines: 10},
		"tail too long":    {ActionID: "x", RunnerID: "a1x9", Op: OpLogs, TailLines: MaxLogsTailLines + 1},
		"negative tail":    {ActionID: "x", RunnerID: "a1x9", Op: OpLogs, TailLines: -1},
		"negative expiry":  {ActionID: "x", RunnerID: "a1x9", Op: OpStop, ExpiresAt: -1},
	} {
		expectInvalid(t, name, a.Validate())
	}
	if ActionCommandID("act-1") != "workloads.action/act-1" {
		t.Fatal(ActionCommandID("act-1"))
	}
}

func TestStatusValidation(t *testing.T) {
	t.Parallel()
	mut := func(f func(s *WorkloadsStatus)) error { s := sampleStatus(); f(&s); return s.Validate() }
	if err := mut(func(s *WorkloadsStatus) { s.Generation = 0; s.Refused = RefusedStrictSandbox; s.Runners = nil }); err != nil {
		t.Fatalf("a runner that applied nothing yet and refuses workloads reports so: %v", err)
	}
	for name, err := range map[string]error{
		"negative generation": mut(func(s *WorkloadsStatus) { s.Generation = -1 }),
		"unknown refusal":     mut(func(s *WorkloadsStatus) { s.Refused = "bored" }),
		"unknown actual":      mut(func(s *WorkloadsStatus) { s.Runners[0].Actual = "sleeping" }),
		"unknown reason":      mut(func(s *WorkloadsStatus) { s.Runners[1].Reason = "moon_phase" }),
		"detail too long":     mut(func(s *WorkloadsStatus) { s.Runners[1].ReasonDetail = strings.Repeat("x", MaxReasonDetailLen+1) }),
		"detail control char": mut(func(s *WorkloadsStatus) { s.Runners[1].ReasonDetail = "a\x1b[31m" }),
		"duplicate runner":    mut(func(s *WorkloadsStatus) { s.Runners[1].ID = s.Runners[0].ID }),
		"negative usage":      mut(func(s *WorkloadsStatus) { s.Runners[0].Usage.MemoryBytes = -1 }),
		"too many runners": mut(func(s *WorkloadsStatus) {
			for len(s.Runners) <= MaxWorkloadRunners {
				s.Runners = append(s.Runners, WorkloadRunnerStatus{ID: fmt.Sprintf("x%d", len(s.Runners)), Actual: ActualIdle})
			}
		}),
		"too many decisions": mut(func(s *WorkloadsStatus) {
			for len(s.Decisions) <= MaxStatusDecisions {
				s.Decisions = append(s.Decisions, GovernorDecision{ID: fmt.Sprintf("d%d", len(s.Decisions)), At: 1,
					Action: DecisionSkip, Reason: ReasonUnknownMetrics})
			}
		}),
		"unknown decision": mut(func(s *WorkloadsStatus) { s.Decisions[0].Action = "panic" }),
		"decision no id":   mut(func(s *WorkloadsStatus) { s.Decisions[0].ID = "" }),
		"too many actions": mut(func(s *WorkloadsStatus) {
			for len(s.Actions) <= MaxStatusActions {
				s.Actions = append(s.Actions, WorkloadActionResult{ActionID: fmt.Sprintf("a%d", len(s.Actions)), RunnerID: "a1x9", Result: ActionDone})
			}
		}),
		"unknown action result": mut(func(s *WorkloadsStatus) { s.Actions[0].Result = "maybe" }),
	} {
		expectInvalid(t, name, err)
	}
}

func TestTokenAndLabelsValidation(t *testing.T) {
	t.Parallel()
	for name, err := range map[string]error{
		"token request kind":    WorkloadsTokenRequest{RequestID: "r", RunnerID: "a1x9", Kind: "admin"}.Validate(),
		"token request no id":   WorkloadsTokenRequest{RunnerID: "a1x9", Kind: TokenRemove}.Validate(),
		"token both":            WorkloadsToken{RequestID: "r", Token: "t", ExpiresAt: 1, Code: TokenCodeNotPermitted}.Validate(),
		"token neither":         WorkloadsToken{RequestID: "r"}.Validate(),
		"token too long":        WorkloadsToken{RequestID: "r", Token: strings.Repeat("t", MaxTokenLen+1), ExpiresAt: 1}.Validate(),
		"token whitespace":      WorkloadsToken{RequestID: "r", Token: "a b", ExpiresAt: 1}.Validate(),
		"token without expiry":  WorkloadsToken{RequestID: "r", Token: "t"}.Validate(),
		"token unknown code":    WorkloadsToken{RequestID: "r", Code: "nope"}.Validate(),
		"labels op":             WorkloadsLabelsRequest{RequestID: "r", RunnerID: "a1x9", Op: "rename"}.Validate(),
		"labels runner":         WorkloadsLabelsRequest{RequestID: "r", RunnerID: "", Op: LabelsRestore}.Validate(),
		"labels result ok+code": WorkloadsLabelsResult{RequestID: "r", OK: true, Code: LabelsCodeGitHubUnavailable}.Validate(),
		"labels result no code": WorkloadsLabelsResult{RequestID: "r"}.Validate(),
		"logs too long":         WorkloadsLogs{ActionID: "a", RunnerID: "a1x9", Data: strings.Repeat("x", MaxLogsBytes+1)}.Validate(),
	} {
		expectInvalid(t, name, err)
	}
	for name, err := range map[string]error{
		"token":        WorkloadsToken{RequestID: "r", Token: "AABB", ExpiresAt: 1}.Validate(),
		"token error":  WorkloadsToken{RequestID: "r", Code: TokenCodeNotPermitted}.Validate(),
		"labels ok":    WorkloadsLabelsResult{RequestID: "r", OK: true}.Validate(),
		"labels error": WorkloadsLabelsResult{RequestID: "r", Code: LabelsCodeRunnerNotFound}.Validate(),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The registration token never reaches a log or an error message: it prints redacted with %v, %+v and slog.
func TestTokenIsRedactedWhenPrinted(t *testing.T) {
	t.Parallel()
	tok := WorkloadsToken{RequestID: "r", Token: "SECRETTOKEN123", ExpiresAt: 1}
	for _, s := range []string{fmt.Sprintf("%v", tok), fmt.Sprintf("%+v", tok), fmt.Sprint(&tok), tok.LogValue().String()} {
		if strings.Contains(s, "SECRETTOKEN123") {
			t.Fatalf("token printed: %s", s)
		}
	}
	b, _ := json.Marshal(tok)
	if !strings.Contains(string(b), "SECRETTOKEN123") {
		t.Fatal("the wire format must carry the token")
	}
}

func TestMetricsValidation(t *testing.T) {
	t.Parallel()
	if err := (Metrics{IntervalSec: 15}).Validate(); err != nil {
		t.Fatalf("metrics with every source unknown are valid (no PSI, no /proc): %v", err)
	}
	mut := func(f func(m *Metrics)) error { m := sampleMetrics(); f(&m); return m.Validate() }
	for name, err := range map[string]error{
		"interval 0":          mut(func(m *Metrics) { m.IntervalSec = 0 }),
		"negative age":        mut(func(m *Metrics) { m.AgeSeconds = -1 }),
		"cpu > 100":           mut(func(m *Metrics) { m.CPU.UsagePercent = 100.5 }),
		"available > total":   mut(func(m *Metrics) { m.Memory.AvailableBytes = m.Memory.TotalBytes + 1 }),
		"swap used > total":   mut(func(m *Metrics) { m.Memory.SwapUsedBytes = m.Memory.SwapTotalBytes + 1 }),
		"psi > 100":           mut(func(m *Metrics) { m.Pressure.IO.FullAvg60 = 101 }),
		"negative psi":        mut(func(m *Metrics) { m.Pressure.CPU.SomeAvg10 = -0.1 }),
		"fs available>total":  mut(func(m *Metrics) { m.Filesystems[0].AvailableBytes = m.Filesystems[0].TotalBytes + 1 }),
		"fs bad mount":        mut(func(m *Metrics) { m.Filesystems[0].Mount = "rel" }),
		"device control char": mut(func(m *Metrics) { m.Disks[0].Device = "sd\na" }),
		"negative rx":         mut(func(m *Metrics) { m.Network[0].RxBytesPerSec = -1 }),
		"workload cpu > 100":  mut(func(m *Metrics) { m.Workloads.CPUPercent = 1000 }),
		"too many disks": mut(func(m *Metrics) {
			for len(m.Disks) <= MaxMetricsDevices {
				m.Disks = append(m.Disks, DiskIO{Device: fmt.Sprintf("d%d", len(m.Disks))})
			}
		}),
		"too many filesystems": mut(func(m *Metrics) {
			for len(m.Filesystems) <= MaxMetricsFilesystems {
				m.Filesystems = append(m.Filesystems, FilesystemUsage{Mount: fmt.Sprintf("/m%d", len(m.Filesystems))})
			}
		}),
		"hardware cpu model long": mut(func(m *Metrics) { m.Hardware.CPUModel = strings.Repeat("x", MaxMetricNameLen*2+1) }),
	} {
		expectInvalid(t, name, err)
	}
}

func TestCapabilitiesWorkloads(t *testing.T) {
	t.Parallel()
	// Additive: a runner without --ci-workloads encodes its capabilities exactly as before.
	b, err := json.Marshal(Capabilities{OS: "linux", Arch: "amd64", Tools: []Tool{}})
	if err != nil || strings.Contains(string(b), "workloads") {
		t.Fatalf("capabilities = %s, %v", b, err)
	}
	if err := sampleCapabilities().Workloads.Validate(); err != nil {
		t.Fatal(err)
	}
	mut := func(f func(w *WorkloadsCapability)) error {
		c := sampleCapabilities()
		f(c.Workloads)
		return c.Workloads.Validate()
	}
	for name, err := range map[string]error{
		"modes without strict sandbox": mut(func(w *WorkloadsCapability) { w.StrictSandbox = false }),
		"dind without docker":          mut(func(w *WorkloadsCapability) { w.Docker = false }),
		"unknown mode":                 mut(func(w *WorkloadsCapability) { w.Modes = []string{"sysbox"} }),
		"duplicate mode":               mut(func(w *WorkloadsCapability) { w.Modes = []string{DockerModeIsolated, DockerModeIsolated} }),
		"unknown driver":               mut(func(w *WorkloadsCapability) { w.CgroupDriver = "lxc" }),
		"version control chars":        mut(func(w *WorkloadsCapability) { w.DockerVersion = "1\x00" }),
	} {
		expectInvalid(t, name, err)
	}
	// Owner decision 3: a --ci-workloads runner without the strict sandbox reports itself, with no modes.
	if err := mut(func(w *WorkloadsCapability) { w.StrictSandbox, w.Modes = false, nil }); err != nil {
		t.Fatalf("a refusing runner reports its capability: %v", err)
	}
	if !(&WorkloadsCapability{StrictSandbox: true, Modes: []string{DockerModeDind}}).Supports(DockerModeDind) ||
		(&WorkloadsCapability{StrictSandbox: true, Modes: []string{DockerModeIsolated}}).Supports(DockerModeDind) ||
		(*WorkloadsCapability)(nil).Supports(DockerModeIsolated) {
		t.Fatal("Supports")
	}
}

// Message routing: the new kinds are commands (durable, ACKed), the new types are not channel events, and the
// grants in runner.authorized gate what a runner may send to a Control Plane that predates them.
func TestWorkloadsKindsAndGrants(t *testing.T) {
	t.Parallel()
	for _, k := range []string{CommandWorkloadsApply, CommandWorkloadsAction} {
		if !kindRE.MatchString(k) || !WorkloadsCommand(k) {
			t.Errorf("%s is not a valid workloads command kind", k)
		}
	}
	if WorkloadsCommand(CommandAssign) {
		t.Error("execution.assign is not a workloads command")
	}
	for _, typ := range []string{TypeWorkloadsStatus, TypeWorkloadsLogs, TypeMetrics, TypeWorkloadsTokenRequest,
		TypeWorkloadsToken, TypeWorkloadsLabelsRequest, TypeWorkloadsLabelsResult} {
		if eventKinds[typ] || typ == TypeCommand || typ == TypeEvent {
			t.Errorf("%s collides with the channel", typ)
		}
	}
	if !Granted([]string{GrantMetrics}, GrantMetrics) || Granted([]string{}, GrantWorkloads) || Granted(nil, GrantMetrics) {
		t.Fatal("Granted")
	}
}

// KIN-217: the foreign container count in a status is bounded.
func TestWorkloadsStatusForeignContainers(t *testing.T) {
	t.Parallel()
	for n, ok := range map[int]bool{0: true, 3: true, -1: false, MaxForeignContainers + 1: false} {
		st := WorkloadsStatus{Runners: []WorkloadRunnerStatus{}, ForeignContainers: &n}
		if err := st.Validate(); (err == nil) != ok {
			t.Errorf("%d: %v", n, err)
		}
	}
}
