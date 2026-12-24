//go:build integration

package sshhost_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost"
	"github.com/tr1gl1de/kindevai/internal/provisioning/app"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

const (
	rootPW = "root-pw-4c1d"
	userPW = "user-pw-8e2b"
	keyPW  = "key-phrase-55a0"
)

// sshd is one disposable Ubuntu sshd container (testdata/sshd), removed when the test ends.
type sshd struct {
	name string
	host string
	port int
	key  ed25519.PrivateKey
}

// startSSHD starts the container and waits until its sshd answers.
func startSSHD(t *testing.T) *sshd {
	t.Helper()
	s := startServer(t)
	deadline := time.Now().Add(time.Minute)
	for {
		_, err := (sshhost.Connector{Timeout: 2 * time.Second}).ScanHostKey(t.Context(), s.host, s.port)
		if err == nil {
			return s
		}
		if time.Now().After(deadline) {
			logs, _ := exec.CommandContext(t.Context(), "docker", "logs", s.name).CombinedOutput()
			t.Fatalf("sshd did not come up: %v\ncontainer log:\n%s", err, logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// startServer builds the image and starts a container. Without Docker the tests skip, except in CI
// (KINDEV_REQUIRE_DOCKER=1), where they must run.
func startServer(t *testing.T) *sshd {
	t.Helper()
	docker := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	project := os.Getenv("COMPOSE_PROJECT_NAME")
	if project == "" {
		project = "kindevai"
	}
	image := project + "-provisioning-sshd:test"
	if out, err := docker("build", "-q", "-t", image, "testdata/sshd"); err != nil {
		if os.Getenv("KINDEV_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker build: %v\n%s", err, out)
		}
		t.Skipf("no usable Docker here (%v); CI runs these tests", err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	name := fmt.Sprintf("%s-sshd-%d", project, time.Now().UnixNano())
	if out, err := docker("run", "-d", "--name", name, "-p", "127.0.0.1::22",
		"-e", "ROOT_PASSWORD="+rootPW, "-e", "USER_PASSWORD="+userPW,
		"-e", "AUTHORIZED_KEY="+strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), image); err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = docker("rm", "-f", "-v", name) })
	out, err := docker("port", name, "22/tcp")
	if err != nil {
		t.Fatalf("docker port: %v %s", err, out)
	}
	host, portStr, err := net.SplitHostPort(strings.Split(out, "\n")[0])
	if err != nil {
		t.Fatalf("docker port %q: %v", out, err)
	}
	port, _ := strconv.Atoi(portStr)
	return &sshd{name: name, host: host, port: port, key: priv}
}

func (s *sshd) exec(t *testing.T, cmd string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "docker", "exec", s.name, "sh", "-c", cmd).CombinedOutput()
	if err != nil {
		t.Fatalf("docker exec %q: %v\n%s", cmd, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (s *sshd) privateKey(t *testing.T, passphrase string) string {
	t.Helper()
	var b *pem.Block
	var err error
	if passphrase == "" {
		b, err = ssh.MarshalPrivateKey(s.key, "")
	} else {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(s.key, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(b))
}

func (s *sshd) known(t *testing.T) domain.KnownHost {
	t.Helper()
	key, err := (sshhost.Connector{}).ScanHostKey(t.Context(), s.host, s.port)
	if err != nil {
		t.Fatal(err)
	}
	kh, err := domain.NewKnownHost(s.host, s.port, key, "owner", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return kh
}

// AC 2: every login and privilege mode against a real sshd: key, key+passphrase, password, root, sudo NOPASSWD and
// sudo with a password; each runs the real preflight as root and parses it.
func TestIntegrationAuthModes(t *testing.T) {
	t.Parallel()
	s := startSSHD(t)
	kh := s.known(t)
	cases := []struct {
		name                        string
		user                        string
		method                      domain.AuthMethod
		pw, key, passphrase, sudoPW string
		want                        domain.Privilege
	}{
		{"root with a password", "root", domain.AuthPassword, rootPW, "", "", "", domain.PrivRoot},
		{"root with a key", "root", domain.AuthKey, "", s.privateKey(t, ""), "", "", domain.PrivRoot},
		{"user with a key and sudo NOPASSWD", "nopass", domain.AuthKey, "", s.privateKey(t, ""), "", "", domain.PrivSudo},
		{"user with a password and sudo password", "withpass", domain.AuthPassword, userPW, "", "", "", domain.PrivSudoPassword},
		{"user with a key+passphrase and sudo password", "withpass", domain.AuthKey, "", s.privateKey(t, keyPW), keyPW, userPW, domain.PrivSudoPassword},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cr, err := domain.NewCredentials(c.method, c.pw, c.key, c.passphrase, c.sudoPW)
			if err != nil {
				t.Fatal(err)
			}
			tg, _ := domain.NewTarget(s.host, s.port, c.user)
			h, err := (sshhost.Connector{}).Connect(t.Context(), tg, cr, kh)
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			p, err := h.Privilege(t.Context())
			if err != nil || p != c.want {
				t.Fatalf("privilege = %s, %v; want %s", p, err, c.want)
			}
			out, err := h.Preflight(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			pf, err := domain.ParsePreflight(out)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if pf.OSID != "ubuntu" || !pf.Systemd || pf.Docker != "27.5.1" || pf.CPUThreads == 0 || pf.MemTotal == 0 ||
				pf.DiskTotal == 0 || pf.AgentInstalled {
				t.Fatalf("preflight = %+v\n%s", pf, out)
			}
		})
	}
	// Wrong secrets are refused, a wrong sudo password does not give root.
	bad, _ := domain.NewCredentials(domain.AuthPassword, "nope", "", "", "")
	tg, _ := domain.NewTarget(s.host, s.port, "root")
	if _, err := (sshhost.Connector{}).Connect(t.Context(), tg, bad, kh); !errors.Is(err, domain.ErrAuth) {
		t.Fatalf("wrong password: %v", err)
	}
	wrongSudo, _ := domain.NewCredentials(domain.AuthPassword, userPW, "", "", "not-the-sudo-pw")
	tg, _ = domain.NewTarget(s.host, s.port, "withpass")
	h, err := (sshhost.Connector{}).Connect(t.Context(), tg, wrongSudo, kh)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := h.Privilege(t.Context()); !errors.Is(err, domain.ErrNoRoot) {
		t.Fatalf("wrong sudo password: %v", err)
	}
}

// AC 1: a host key other than the confirmed one is refused before any login.
func TestIntegrationHostKeyMismatch(t *testing.T) {
	t.Parallel()
	s := startSSHD(t)
	kh := s.known(t)
	kh.Key.Fingerprint = "SHA256:AAAAg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"
	cr, _ := domain.NewCredentials(domain.AuthPassword, rootPW, "", "", "")
	tg, _ := domain.NewTarget(s.host, s.port, "root")
	if _, err := (sshhost.Connector{}).Connect(t.Context(), tg, cr, kh); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("connect = %v, want a host key mismatch", err)
	}
}

// AC 5: the preflight changes nothing on the server — no file outside the login's own traces (logs, sudo and
// session state) is created or modified.
func TestIntegrationPreflightChangesNothing(t *testing.T) {
	t.Parallel()
	s := startSSHD(t)
	cr, _ := domain.NewCredentials(domain.AuthPassword, userPW, "", "", "")
	tg, _ := domain.NewTarget(s.host, s.port, "withpass")
	h, err := (sshhost.Connector{}).Connect(t.Context(), tg, cr, s.known(t))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := h.Privilege(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.exec(t, "touch /run/preflight-marker && sleep 1")
	if _, err := h.Preflight(t.Context()); err != nil {
		t.Fatal(err)
	}
	changed := s.exec(t, `find / -xdev \( -path /proc -o -path /sys -o -path /dev -o -path /run -o -path /tmp `+
		`-o -path /var/log -o -path /var/lib/sudo -o -path /home/withpass/.cache \) -prune -o -newer /run/preflight-marker -print`)
	if changed != "" {
		t.Fatalf("the preflight changed files:\n%s", changed)
	}
}

// fakeInstaller stands in for install.sh (which downloads a release): it keeps install.sh's contract — the unit and
// the registration are written once and kept on later runs — and records each run.
const fakeInstaller = `#!/bin/sh
set -eu
tok=''
while [ $# -gt 0 ]; do
  case $1 in --token-file) tok=$2; shift 2 ;; *) shift ;; esac
done
mkdir -p /var/lib/kindevai-runner /etc/systemd/system
if [ ! -e /var/lib/kindevai-runner/config.json ] && [ -n "$tok" ]; then cp "$tok" /var/lib/kindevai-runner/config.json; fi
[ -e /etc/systemd/system/kindevai-runner.service ] ||
  echo 'ExecStart=/usr/local/bin/ai-runner run --ci-workloads' >/etc/systemd/system/kindevai-runner.service
echo run >>/var/lib/kindevai-runner/installs
echo "installer ran"
`

func (c *countingTokens) RevokeEnrollmentToken(context.Context, auth.Principal, string) error {
	return nil
}

type countingTokens struct {
	mu sync.Mutex
	n  int
}

func (c *countingTokens) IssueEnrollmentToken(context.Context, auth.Principal) (string, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n++
	return fmt.Sprint("tok", c.n), []byte(fmt.Sprintf("enrollment-token-%d-abcdef", c.n)), nil
}

// AC 4 (and 3 against a real server): provisioning the same server twice installs once, registers once and writes
// no second unit; the credentials and the token appear neither in the database nor in the logs.
func TestIntegrationReprovisioningIsIdempotent(t *testing.T) {
	t.Parallel()
	s := startSSHD(t)
	d := dbtest.Open(t)
	repo := sqlite.New(d)
	tokens := &countingTokens{}
	var logs strings.Builder
	var mu sync.Mutex
	n := 0
	svc := &app.Service{KnownHosts: repo, Jobs: repo, Net: sshhost.Connector{}, Tokens: tokens,
		Server: "https://cp.example.com", Version: "dev", Installer: []byte(fakeInstaller), Now: time.Now,
		NewID:  func() string { mu.Lock(); defer mu.Unlock(); n++; return fmt.Sprint("job", n) },
		Logger: slog.New(slog.NewTextHandler(&logs, nil))}
	owner := auth.Principal{UserID: "owner", Owner: true}
	key, err := svc.ScanHostKey(t.Context(), owner, s.host, s.port)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmHostKey(t.Context(), owner, s.host, s.port, key.Key); err != nil {
		t.Fatal(err)
	}
	provision := func() domain.Job {
		cr, _ := domain.NewCredentials(domain.AuthPassword, userPW, "", "", "")
		tg, _ := domain.NewTarget(s.host, s.port, "withpass")
		j, err := svc.Start(t.Context(), owner, tg, cr)
		if err != nil {
			t.Fatal(err)
		}
		j = waitJob(t, svc, owner, j.ID, domain.StatusAwaiting)
		if _, err := svc.Confirm(t.Context(), owner, j.ID,
			domain.Consent{Dangerous: j.Plan.Dangerous(), DockerAccess: j.Plan.GrantsDocker()}); err != nil {
			t.Fatal(err)
		}
		return waitJob(t, svc, owner, j.ID, domain.StatusSucceeded)
	}
	first := provision()
	if !first.Plan.Runs(domain.StepEnroll) || first.Plan.Runs(domain.StepDocker) {
		t.Fatalf("first plan = %+v", first.Plan)
	}
	second := provision()
	if !second.Preflight.AgentInstalled || !second.Preflight.AgentEnrolled || second.Plan.Runs(domain.StepEnroll) {
		t.Fatalf("second preflight/plan = %+v %+v", second.Preflight, second.Plan)
	}
	if tokens.n != 1 {
		t.Fatalf("enrollment tokens issued = %d, want 1", tokens.n)
	}
	if got := s.exec(t, "ls /etc/systemd/system | grep -c kindevai; cat /var/lib/kindevai-runner/config.json; wc -l </var/lib/kindevai-runner/installs"); got != "1\nenrollment-token-1-abcdef\n2" {
		t.Fatalf("server state = %q", got)
	}
	if s.exec(t, "ls /tmp | wc -l") != "0" {
		t.Fatal("the install left its token file behind")
	}
	var stored strings.Builder
	rows, err := d.QueryContext(t.Context(), "SELECT * FROM provisioning_jobs")
	if err != nil {
		t.Fatal(err)
	}
	cols, _ := rows.Columns()
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		_ = rows.Scan(ptrs...)
		fmt.Fprint(&stored, vals...)
	}
	_ = rows.Close()
	for _, secret := range []string{userPW, "enrollment-token-1"} {
		if strings.Contains(stored.String(), secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("secret %q stored or logged", secret)
		}
	}
}

// AC (KIN-255): after the installer ran, the ExecStart systemd uses must have --ci-workloads, wherever it comes from;
// otherwise the job fails and says so, instead of leaving CI workloads off unnoticed.
func TestIntegrationInstallChecksCIWorkloads(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	const unit = "/etc/systemd/system/kindevai-runner.service"
	for name, tc := range map[string]struct {
		unit, dropIn string
		ok           bool
	}{
		"merged":                       {"ExecStart=/usr/local/bin/ai-runner run --data-dir /srv/r --ci-workloads", "", true},
		"merged, continued":            {"ExecStart=/usr/local/bin/ai-runner run \\\n# CI\n\t--ci-workloads", "", true},
		"not merged":                   {"# add --ci-workloads here\nExecStart=/usr/local/bin/ai-runner run", "", false},
		"hidden by a drop-in":          {"ExecStart=/usr/local/bin/ai-runner run --ci-workloads", "ExecStart=\nExecStart=/usr/local/bin/ai-runner run", false},
		"a drop-in with the flag":      {"ExecStart=/usr/local/bin/ai-runner run --ci-workloads", "ExecStart=\nExecStart=/usr/local/bin/ai-runner run --ci-workloads", true},
		"a drop-in about other things": {"ExecStart=/usr/local/bin/ai-runner run --ci-workloads", "Environment=A=1", true},
	} {
		t.Run(name, func(t *testing.T) { //nolint:paralleltest // the cases share the server's one unit file
			installer := "mkdir -p " + unit + ".d; rm -f " + unit + ".d/*\n" +
				"printf '%b\\n' '[Service]\\n" + strings.ReplaceAll(strings.ReplaceAll(tc.unit, `\`, `\\`), "\n", `\n`) + "' >" + unit + "\n"
			if tc.dropIn != "" {
				installer += "printf '%b\\n' '[Service]\\n" + strings.ReplaceAll(tc.dropIn, "\n", `\n`) + "' >" + unit + ".d/override.conf\n"
			}
			cmd := exec.CommandContext(t.Context(), "docker", "exec", "-i", s.name, "sh", "-c", sshhost.InstallScript, "sh",
				"https://cp.example.com", "", "", "no", "yes")
			cmd.Stdin = strings.NewReader("\n" + installer)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok || strings.Contains(string(out), "starts without --ci-workloads") == tc.ok {
				t.Fatalf("err %v\n%s\n%s", err, out, s.exec(t, "cat "+unit))
			}
		})
	}
}

// AC (KIN-317): the check says whether the installed runner can use Docker by what systemd uses, not by any mention in
// the file; and an install the Owner did not allow to grant access stops before the installer when it would.
func TestIntegrationDockerAccess(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.exec(t, "groupadd -f docker; groupadd -f video; useradd -r -G docker indocker; useradd -r plain")
	const unit, flag = "/etc/systemd/system/kindevai-runner.service", "ExecStart=/usr/local/bin/ai-runner run --ci-workloads"
	for name, tc := range map[string]struct {
		unit, dropIn string
		ci, docker   string
		systemctl    string // what "systemctl cat" prints; "" when it does not work
	}{
		"not yet":                      {"User=plain\nExecStart=/usr/local/bin/ai-runner run", "", "no", "no", ""},
		"only comments mention them":   {"# --ci-workloads\n# SupplementaryGroups=docker\nUser=plain\nExecStart=/usr/local/bin/ai-runner run", "", "no", "no", ""},
		"the flag without the group":   {"User=plain\n" + flag, "", "yes", "no", ""},
		"both":                         {"User=plain\nSupplementaryGroups=video docker\n" + flag, "", "yes", "yes", ""},
		"spaces around the equals":     {"User = plain\n" + flag, "", "yes", "no", ""},
		"the user is in the group":     {"User=indocker\n" + flag, "", "yes", "yes", ""},
		"root":                         {flag, "", "yes", "yes", ""},
		"the group reset by a drop-in": {"User=plain\nSupplementaryGroups=docker\n" + flag, "SupplementaryGroups=", "yes", "no", ""},
		"another user in a drop-in":    {"User=indocker\n" + flag, "User=plain", "yes", "no", ""},
		"another user in a drop-in outside /etc": {flag, "", "yes", "no", "# " + unit + "\\n[Service]\\n" + flag +
			"\\n\\n# /run/systemd/system/kindevai-runner.service.d/o.conf\\n[Service]\\nUser=plain"},
	} {
		t.Run(name, func(t *testing.T) { //nolint:paralleltest // the cases share the server's one unit file
			s.exec(t, "mkdir -p "+unit+".d; rm -f "+unit+".d/* /tmp/ran; printf '[Service]\n"+tc.unit+"\n' >"+unit)
			if tc.dropIn != "" {
				s.exec(t, "printf '[Service]\n"+tc.dropIn+"\n' >"+unit+".d/o.conf")
			}
			s.exec(t, "rm -f /usr/local/bin/systemctl")
			if tc.systemctl != "" {
				s.exec(t, "printf '#!/bin/sh\\nprintf \"%%b\\\\n\" \"%s\"\\n' '"+tc.systemctl+"' >/usr/local/bin/systemctl; chmod 0755 /usr/local/bin/systemctl")
			}
			run := func(stdin, script string, args ...string) (string, error) {
				cmd := exec.CommandContext(t.Context(), "docker", append([]string{"exec", "-i", s.name, "sh", "-c", script, "sh"}, args...)...)
				cmd.Stdin = strings.NewReader(stdin)
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			out, err := run("", sshhost.PreflightScript)
			if err != nil || !strings.Contains(out, "\nagent_ci_workloads="+tc.ci+"\n") || !strings.Contains(out, "\nagent_docker_access="+tc.docker+"\n") {
				t.Fatalf("preflight %v\n%s", err, out)
			}
			has := tc.ci == "yes" && tc.docker == "yes"
			out, err = run("\ntouch /tmp/ran\n", sshhost.InstallScript, "https://cp.example.com", "", "", "no", "no")
			ran := s.exec(t, "[ -e /tmp/ran ] && echo yes || echo no") == "yes"
			if ran != has || (err == nil) != has {
				t.Fatalf("install without consent: ran %v, err %v\n%s", ran, err, out)
			}
		})
	}
}

func waitJob(t *testing.T, svc *app.Service, owner auth.Principal, id string, want domain.Status) domain.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for {
		j, err := svc.Job(t.Context(), owner, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		if j.Status.Final() || time.Now().After(deadline) {
			t.Fatalf("job %s: %s %s %s\n%s", id, j.Status, j.ErrorCode, j.Error, strings.Join(j.Log, "\n"))
		}
		time.Sleep(100 * time.Millisecond)
	}
}
