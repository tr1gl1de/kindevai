package domain

import (
	"bufio"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Preflight is what the read-only check found on the server (KIN-A-30 §4.2). It comes from the server, so it is
// untrusted: ParsePreflight keeps only known keys, bounded and printable values.
type Preflight struct {
	Hostname   string `json:"hostname"`
	OSID       string `json:"osId"`        // os-release ID, e.g. ubuntu
	OSVersion  string `json:"osVersion"`   // os-release VERSION_ID, e.g. 24.04
	OSName     string `json:"osName"`      // PRETTY_NAME
	Kernel     string `json:"kernel"`      // uname -r
	Arch       string `json:"arch"`        // uname -m
	CPUModel   string `json:"cpuModel"`    //
	CPUCores   int    `json:"cpuCores"`    // physical cores
	CPUThreads int    `json:"cpuThreads"`  // logical CPUs
	MemTotal   int64  `json:"memTotalKiB"` // /proc/meminfo
	MemAvail   int64  `json:"memAvailableKiB"`
	SwapTotal  int64  `json:"swapTotalKiB"`
	SwapFree   int64  `json:"swapFreeKiB"`
	DiskTotal  int64  `json:"diskTotalKiB"` // the root filesystem
	DiskFree   int64  `json:"diskFreeKiB"`
	CPUBusy    int    `json:"cpuBusyPercent"`  // over a one-second sample
	DiskBusy   int    `json:"diskBusyPercent"` // the busiest disk over the same second
	Load1      string `json:"load1"`
	Load5      string `json:"load5"`
	Load15     string `json:"load15"`
	Networks   []Net  `json:"networks"`

	Systemd           bool     `json:"systemd"`
	PackageManager    bool     `json:"apt"`
	Docker            string   `json:"dockerVersion"`  // "" when Docker is not installed
	Compose           string   `json:"composeVersion"` // "" when the Compose plugin is not installed
	CgroupV2          bool     `json:"cgroupV2"`
	ContainersRunning int      `json:"containersRunning"`
	ManagedWorkloads  int      `json:"managedWorkloads"` // containers labelled io.kindevai.managed=true
	AgentInstalled    bool     `json:"agentInstalled"`   // the kindevai-runner unit exists
	AgentCIWorkloads  bool     `json:"agentCiWorkloads"` // its unit starts it with --ci-workloads
	AgentEnrolled     bool     `json:"agentEnrolled"`    // and holds a registration
	AgentState        string   `json:"agentState"`       // systemctl is-active
	GitHub            string   `json:"github"`           // reachability of github.com: yes, no or unknown (no curl yet)
	Registry          string   `json:"registry"`         // ghcr.io, where runner images come from: yes, no or unknown
	Missing           []string `json:"missingTools"`     // of curl, tar, git, ca-certificates
}

// Net is one network interface and its throughput over the sample second.
type Net struct {
	Name  string `json:"name"`
	RxBps int64  `json:"rxBytesPerSecond"`
	TxBps int64  `json:"txBytesPerSecond"`
}

// Preflight output limits.
const (
	MaxPreflightBytes = 64 << 10
	maxValueLen       = 200
	maxNets           = 32
)

// RequiredTools are what the install needs on the server besides apt; missing ones are installed by the plan.
var RequiredTools = []string{"ca-certificates", "curl", "git", "tar"}

// ParsePreflight reads the check's "key=value" lines. Unknown keys and malformed values are ignored; a missing
// "end=ok" line means the check did not finish.
func ParsePreflight(out string) (Preflight, error) {
	if len(out) > MaxPreflightBytes {
		return Preflight{}, fmt.Errorf("preflight output too large")
	}
	var p Preflight
	done := false
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 4096), MaxPreflightBytes)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = clean(v)
		switch k {
		case "hostname":
			p.Hostname = v
		case "os_id":
			p.OSID = strings.ToLower(v)
		case "os_version":
			p.OSVersion = v
		case "os_name":
			p.OSName = v
		case "kernel":
			p.Kernel = v
		case "arch":
			p.Arch = v
		case "cpu_model":
			p.CPUModel = v
		case "cpu_cores":
			p.CPUCores = atoi(v)
		case "cpu_threads":
			p.CPUThreads = atoi(v)
		case "mem_total_kib":
			p.MemTotal = atoi64(v)
		case "mem_available_kib":
			p.MemAvail = atoi64(v)
		case "swap_total_kib":
			p.SwapTotal = atoi64(v)
		case "swap_free_kib":
			p.SwapFree = atoi64(v)
		case "disk_total_kib":
			p.DiskTotal = atoi64(v)
		case "disk_free_kib":
			p.DiskFree = atoi64(v)
		case "cpu_busy_pct":
			p.CPUBusy = min(atoi(v), 100)
		case "disk_busy_pct":
			p.DiskBusy = min(atoi(v), 100)
		case "load":
			if f := strings.Fields(v); len(f) >= 3 && allNumeric(f[:3]) {
				p.Load1, p.Load5, p.Load15 = f[0], f[1], f[2]
			}
		case "net":
			if f := strings.Fields(v); len(f) == 3 && len(p.Networks) < maxNets {
				p.Networks = append(p.Networks, Net{Name: f[0], RxBps: atoi64(f[1]), TxBps: atoi64(f[2])})
			}
		case "systemd":
			p.Systemd = v == "yes"
		case "apt":
			p.PackageManager = v == "yes"
		case "docker":
			p.Docker = v
		case "compose":
			p.Compose = v
		case "cgroup_v2":
			p.CgroupV2 = v == "yes"
		case "containers_running":
			p.ContainersRunning = atoi(v)
		case "managed_workloads":
			p.ManagedWorkloads = atoi(v)
		case "agent_installed":
			p.AgentInstalled = v == "yes"
		case "agent_ci_workloads":
			p.AgentCIWorkloads = v == "yes"
		case "agent_enrolled":
			p.AgentEnrolled = v == "yes"
		case "agent_state":
			p.AgentState = v
		case "github":
			p.GitHub = reach(v)
		case "registry":
			p.Registry = reach(v)
		case "missing":
			if slices.Contains(RequiredTools, v) && !slices.Contains(p.Missing, v) {
				p.Missing = append(p.Missing, v)
			}
		case "end":
			done = v == "ok"
		}
	}
	if !done {
		return Preflight{}, fmt.Errorf("the preflight check did not finish")
	}
	return p, nil
}

// Blockers are the reasons the server cannot be provisioned; empty when it can.
func (p Preflight) Blockers() []string {
	var b []string
	if p.OSID != "ubuntu" && p.OSID != "debian" {
		b = append(b, "unsupported_os") // Ubuntu and Debian only in the MVP
	}
	if p.Arch != "x86_64" && p.Arch != "aarch64" {
		b = append(b, "unsupported_arch")
	}
	if !p.Systemd {
		b = append(b, "no_systemd")
	}
	if !p.PackageManager {
		b = append(b, "no_apt")
	}
	if p.AgentInstalled && !p.AgentCIWorkloads {
		// install.sh keeps an existing unit as it is: CI workloads would silently stay off. The Owner adds
		// --ci-workloads to its ExecStart (and SupplementaryGroups=docker) first.
		b = append(b, "agent_without_ci_workloads")
	}
	if p.GitHub == "no" {
		b = append(b, "github_unreachable") // the runner release is downloaded from GitHub
	}
	return b
}

func clean(v string) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, strings.TrimSpace(v))
	if len(v) > maxValueLen {
		v = v[:maxValueLen]
	}
	return v
}

func reach(v string) string {
	if v == "yes" || v == "no" {
		return v
	}
	return "unknown"
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func atoi64(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func allNumeric(f []string) bool {
	for _, s := range f {
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return false
		}
	}
	return true
}
