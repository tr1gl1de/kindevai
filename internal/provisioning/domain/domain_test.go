package domain_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

func TestNewTarget(t *testing.T) {
	t.Parallel()
	cases := []struct {
		host, user string
		port       int
		wantHost   string
		wantAddr   string
		ok         bool
	}{
		{"203.0.113.7", "root", 0, "203.0.113.7", "203.0.113.7:22", true},
		{"2001:db8::1", "deploy", 2222, "2001:db8::1", "[2001:db8::1]:2222", true},
		{"[2001:DB8::1]", "deploy", 22, "2001:db8::1", "[2001:db8::1]:22", true},
		{"Build-01.Example.com.", "ubuntu", 22, "build-01.example.com", "build-01.example.com:22", true},
		{"", "root", 22, "", "", false},
		{"bad host", "root", 22, "", "", false},
		{"-x.example.com", "root", 22, "", "", false},
		{"fe80::1%eth0", "root", 22, "", "", false},
		{"0.0.0.0", "root", 22, "", "", false},
		{"[203.0.113.7]", "root", 22, "", "", false},
		{"example.com", "root", 70000, "", "", false},
		{"example.com", "root; rm -rf /", 22, "", "", false},
		{"example.com", "-oProxyCommand", 22, "", "", false},
		{"example.com", "", 22, "", "", false},
	}
	for _, c := range cases {
		got, err := domain.NewTarget(c.host, c.port, c.user)
		if c.ok != (err == nil) {
			t.Fatalf("NewTarget(%q,%d,%q) err = %v, want ok=%v", c.host, c.port, c.user, err, c.ok)
		}
		if c.ok && (got.Host != c.wantHost || got.Address() != c.wantAddr) {
			t.Fatalf("NewTarget(%q) = %+v (%s), want %s %s", c.host, got, got.Address(), c.wantHost, c.wantAddr)
		}
		if !c.ok && !errors.Is(err, domain.ErrInvalidTarget) {
			t.Fatalf("NewTarget(%q) err = %v, want ErrInvalidTarget", c.host, err)
		}
	}
}

const testKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"

func TestNewCredentials(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                        string
		method                      domain.AuthMethod
		pw, key, passphrase, sudoPW string
		ok                          bool
	}{
		{"password", domain.AuthPassword, "pw-secret", "", "", "", true},
		{"key", domain.AuthKey, "", testKey, "", "", true},
		{"key with passphrase and sudo password", domain.AuthKey, "", testKey, "phrase", "sudo-secret", true},
		{"password with key", domain.AuthPassword, "pw", testKey, "", "", false},
		{"no password", domain.AuthPassword, "", "", "", "", false},
		{"key that is not a key", domain.AuthKey, "", "hello", "", "", false},
		{"multi-line password", domain.AuthPassword, "a\nb", "", "", "", false},
		{"unknown method", "agent", "", "", "", "", false},
	}
	for _, c := range cases {
		_, err := domain.NewCredentials(c.method, c.pw, c.key, c.passphrase, c.sudoPW)
		if c.ok != (err == nil) {
			t.Fatalf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// Credentials must never be printable: fmt, slog and JSON all hide them (acceptance: no credentials in logs).
func TestCredentialsNeverPrinted(t *testing.T) {
	t.Parallel()
	c, err := domain.NewCredentials(domain.AuthKey, "", testKey, "phrase-xyz", "sudo-xyz")
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	slog.New(slog.NewJSONHandler(&log, nil)).Info("job", "creds", c)
	js, _ := json.Marshal(struct{ C domain.Credentials }{c})
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%+v %#v %v", c, c, &c), log.String(), string(js)} {
		for _, secret := range []string{"phrase-xyz", "sudo-xyz", "OPENSSH"} {
			if strings.Contains(s, secret) {
				t.Fatalf("credentials leaked %q in %q", secret, s)
			}
		}
	}
	if got := string(c.SudoPasswordFor()); got != "sudo-xyz" {
		t.Fatalf("SudoPasswordFor = %q", got)
	}
	pw, _ := domain.NewCredentials(domain.AuthPassword, "login-pw", "", "", "")
	if got := string(pw.SudoPasswordFor()); got != "login-pw" {
		t.Fatalf("password login: SudoPasswordFor = %q, want the login password", got)
	}
	buf := c.Passphrase
	c.Wipe()
	if len(c.Secrets()) != 0 || strings.Trim(string(buf), "\x00") != "" {
		t.Fatalf("Wipe left secrets: %q", buf)
	}
	if got := domain.Scrub("x sudo-xyz y", [][]byte{[]byte("sudo-xyz")}); got != "x [redacted] y" {
		t.Fatalf("Scrub = %q", got)
	}
}

const fp = "SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"

func TestKnownHostCheck(t *testing.T) {
	t.Parallel()
	key, err := domain.NewHostKey("ssh-ed25519", fp)
	if err != nil {
		t.Fatal(err)
	}
	kh, err := domain.NewKnownHost("[2001:db8::2]", 0, key, "u1", time.Now())
	if err != nil || kh.Host != "2001:db8::2" || kh.Port != 22 {
		t.Fatalf("NewKnownHost = %+v, %v", kh, err)
	}
	if err := kh.Check(key); err != nil {
		t.Fatalf("same key: %v", err)
	}
	other, _ := domain.NewHostKey("ssh-ed25519", "SHA256:AAAAg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8")
	if err := kh.Check(other); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("other key: %v, want mismatch", err)
	}
	if err := kh.Check(domain.HostKey{Type: "rsa-sha2-512", Fingerprint: fp}); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("other type: %v, want mismatch", err)
	}
	for _, bad := range []string{"", "MD5:aa", "SHA256:short", fp + "x"} {
		if _, err := domain.NewHostKey("ssh-ed25519", bad); !errors.Is(err, domain.ErrInvalidHostKey) {
			t.Fatalf("NewHostKey(%q) = %v", bad, err)
		}
	}
}

const goodPreflight = `hostname=build-01
os_id=ubuntu
os_version=24.04
os_name=Ubuntu 24.04.1 LTS
kernel=6.8.0-45-generic
arch=x86_64
cpu_model=AMD EPYC 7B13
cpu_cores=4
cpu_threads=8
mem_total_kib=16384000
mem_available_kib=12000000
swap_total_kib=0
swap_free_kib=0
disk_total_kib=100000000
disk_free_kib=60000000
cpu_busy_pct=7
disk_busy_pct=2
load=0.10 0.20 0.30
net=eth0 1200 3400
systemd=yes
apt=yes
docker=
compose=
cgroup_v2=yes
containers_running=0
managed_workloads=0
agent_installed=no
agent_enrolled=no
agent_state=inactive
github=yes
registry=yes
missing=git
missing=rm -rf /
end=ok
`

func TestParsePreflight(t *testing.T) {
	t.Parallel()
	p, err := domain.ParsePreflight(goodPreflight + "unknown=1\nhostname2\n")
	if err != nil {
		t.Fatal(err)
	}
	if p.OSID != "ubuntu" || p.CPUThreads != 8 || p.MemTotal != 16384000 || p.Load15 != "0.30" ||
		len(p.Networks) != 1 || p.Networks[0].TxBps != 3400 || !p.CgroupV2 || p.Docker != "" {
		t.Fatalf("parsed %+v", p)
	}
	if len(p.Missing) != 1 || p.Missing[0] != "git" {
		t.Fatalf("missing = %v: unknown package names must be dropped", p.Missing)
	}
	if len(p.Blockers()) != 0 {
		t.Fatalf("blockers = %v", p.Blockers())
	}
	if _, err := domain.ParsePreflight("hostname=x\n"); err == nil {
		t.Fatal("unfinished preflight accepted")
	}
	if _, err := domain.ParsePreflight(strings.Repeat("x", domain.MaxPreflightBytes+1)); err == nil {
		t.Fatal("oversized preflight accepted")
	}
	centos := strings.Replace(goodPreflight, "os_id=ubuntu", "os_id=centos", 1)
	if p, _ := domain.ParsePreflight(centos); len(p.Blockers()) != 1 || p.Blockers()[0] != "unsupported_os" {
		t.Fatalf("centos blockers = %v", p.Blockers())
	}
}

// all is the Owner's consent to everything a plan may ask for.
var all = domain.Consent{Dangerous: true, DockerAccess: true}

func TestPlan(t *testing.T) {
	t.Parallel()
	p, _ := domain.ParsePreflight(goodPreflight)
	pl := domain.NewPlan(p)
	if !pl.Runs(domain.StepPackages) || !pl.Runs(domain.StepDocker) || !pl.Runs(domain.StepRunner) ||
		!pl.Runs(domain.StepEnroll) || !pl.Dangerous() || pl.Packages() != "git docker.io" {
		t.Fatalf("fresh server plan = %+v (%q)", pl, pl.Packages())
	}
	// Re-provisioning a server that already runs Docker and an enrolled agent: nothing dangerous, no second
	// registration (acceptance: no second unit/agent).
	p.Missing, p.Docker, p.AgentInstalled, p.AgentEnrolled = nil, "27.5.1", true, true
	pl = domain.NewPlan(p)
	if pl.Runs(domain.StepPackages) || pl.Runs(domain.StepDocker) || pl.Runs(domain.StepEnroll) || pl.Dangerous() ||
		pl.Packages() != "" {
		t.Fatalf("provisioned server plan = %+v", pl)
	}
}

func TestJobLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	tg, _ := domain.NewTarget("example.com", 22, "root")
	j := domain.NewJob("j1", tg, domain.AuthKey, "u1", now)
	if err := j.Confirm(all, now); !errors.Is(err, domain.ErrJobState) {
		t.Fatalf("confirm before preflight: %v", err)
	}
	p, _ := domain.ParsePreflight(goodPreflight)
	if err := j.Checked(p, domain.PrivRoot, now); err != nil || j.Status != domain.StatusAwaiting {
		t.Fatalf("Checked: %v %s", err, j.Status)
	}
	if err := j.Confirm(domain.Consent{DockerAccess: true}, now); !errors.Is(err, domain.ErrDangerousNotOK) {
		t.Fatalf("confirm without the dangerous steps: %v", err)
	}
	if err := j.Confirm(domain.Consent{Dangerous: true}, now); !errors.Is(err, domain.ErrDockerAccessNotOK) {
		t.Fatalf("confirm without the access to Docker: %v", err)
	}
	if err := j.Confirm(all, now); err != nil || j.Status != domain.StatusInstalling {
		t.Fatalf("Confirm: %v %s", err, j.Status)
	}
	if err := j.Cancel(now); !errors.Is(err, domain.ErrJobState) {
		t.Fatalf("cancel while installing: %v", err)
	}
	if err := j.Succeed(now); err != nil || j.FinishedAt == nil {
		t.Fatalf("Succeed: %v", err)
	}
	if err := j.Fail(domain.FailInstall, "x", now); !errors.Is(err, domain.ErrJobState) {
		t.Fatalf("fail after success: %v", err)
	}

	blocked := domain.NewJob("j2", tg, domain.AuthKey, "u1", now)
	p.OSID = "fedora"
	_ = blocked.Checked(p, domain.PrivRoot, now)
	if err := blocked.Confirm(all, now); !errors.Is(err, domain.ErrUnsupportedHost) {
		t.Fatalf("blocked confirm: %v", err)
	}
	for i := range domain.MaxLogLines + 5 {
		blocked.AddLog(fmt.Sprint("line ", i))
	}
	if len(blocked.Log) != domain.MaxLogLines || blocked.Log[0] != "line 5" {
		t.Fatalf("log kept %d lines, first %q", len(blocked.Log), blocked.Log[0])
	}
}

// Review findings (KIN-210): short secrets could not be scrubbed, and a private key is scrubbed line by line.
func TestScrubbableSecrets(t *testing.T) {
	t.Parallel()
	if _, err := domain.NewCredentials(domain.AuthPassword, "abc", "", "", ""); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("3-character password: %v", err)
	}
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"
	c, err := domain.NewCredentials(domain.AuthKey, "", key, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := domain.Scrub("echo b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ", c.Secrets()); strings.Contains(got, "b3Blbn") {
		t.Fatalf("a private key line survived: %q", got)
	}
}

// AC (KIN-255): an installed runner without --ci-workloads does not block the plan: the installer merges the flag. AC
// (KIN-317): whenever the runner gets access to Docker, root-equivalent on the server, the plan says to whom, and the
// install does not start without the Owner's consent to exactly that, also when nothing else needs one.
func TestRunnerStepGrantsDocker(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	tg, _ := domain.NewTarget("example.com", 22, "root")
	// Docker and the tools are there: no step changes the system.
	ready := strings.Replace(strings.Replace(goodPreflight, "docker=\n", "docker=27.5.1\n", 1), "missing=git\n", "", 1)
	for name, tc := range map[string]struct {
		agent, reason string
		grant         domain.DockerAccess
	}{
		"new runner":                    {"agent_installed=no", "", domain.DockerAccessNew},
		"existing, neither":             {"agent_installed=yes\nagent_ci_workloads=no\nagent_docker_access=no", "upgrade_merge", domain.DockerAccessAdded},
		"existing, the flag only":       {"agent_installed=yes\nagent_ci_workloads=yes\nagent_docker_access=no", "upgrade", domain.DockerAccessAdded},
		"existing, Docker only":         {"agent_installed=yes\nagent_ci_workloads=no\nagent_docker_access=yes", "upgrade_merge", domain.DockerAccessCI},
		"existing, both":                {"agent_installed=yes\nagent_ci_workloads=yes\nagent_docker_access=yes", "upgrade", ""},
		"existing, the check said less": {"agent_installed=yes", "upgrade_merge", domain.DockerAccessAdded},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, err := domain.ParsePreflight(strings.Replace(ready, "agent_installed=no", tc.agent, 1))
			if err != nil {
				t.Fatal(err)
			}
			j := domain.NewJob("j1", tg, domain.AuthKey, "u1", now)
			if err := j.Checked(p, domain.PrivRoot, now); err != nil {
				t.Fatal(err)
			}
			if len(j.Plan.Blockers) != 0 || j.Plan.Dangerous() {
				t.Fatalf("plan %+v", j.Plan)
			}
			for _, s := range j.Plan.Steps {
				if s.ID == domain.StepRunner && (!s.Run || s.Reason != tc.reason || s.DockerAccess != tc.grant) {
					t.Fatalf("runner step %+v", s)
				}
			}
			err = j.Confirm(domain.Consent{Dangerous: true}, now)
			if tc.grant == "" {
				if err != nil {
					t.Fatalf("nothing is granted, but: %v", err)
				}
				return
			}
			if !errors.Is(err, domain.ErrDockerAccessNotOK) || j.Status != domain.StatusAwaiting {
				t.Fatalf("started without the consent: %v %s", err, j.Status)
			}
			if err := j.Confirm(domain.Consent{DockerAccess: true}, now); err != nil {
				t.Fatal(err)
			}
		})
	}
}
