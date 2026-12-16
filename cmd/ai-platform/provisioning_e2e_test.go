package main

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost/sshtest"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

const provPreflight = `hostname=build-01
os_id=ubuntu
os_version=24.04
os_name=Ubuntu 24.04.1 LTS
kernel=6.8.0-45-generic
arch=x86_64
cpu_threads=4
systemd=yes
apt=yes
docker=
github=yes
registry=yes
agent_installed=no
agent_enrolled=no
missing=git
end=ok
`

// ubuntuWithSudoPassword answers like an Ubuntu server for a user whose sudo asks for "sudo-pw-7f3a". The install
// echoes what it got on stdin — a careless or hostile server — so the test can prove the Control Plane scrubs it.
func ubuntuWithSudoPassword(cmd string, in []byte) (string, uint32) {
	switch {
	case cmd == "id -u":
		return "1000\n", 0
	case cmd == "sudo -n true":
		return "", 1
	case !strings.HasPrefix(cmd, "sudo -k -S -p '' -- ") || !bytes.HasPrefix(in, []byte("sudo-pw-7f3a\n")):
		return "sudo: 1 incorrect password attempt\n", 1
	case strings.Contains(cmd, "provisioning preflight"):
		return provPreflight, 0
	case strings.Contains(cmd, "provisioning install"):
		lines := strings.SplitN(string(in), "\n", 3)
		return "echo: " + lines[0] + "\necho: " + lines[1] + "\nkindevai: provisioning finished\n", 0
	default:
		return "", 0
	}
}

// AC 1, 3 and the flow end to end (KIN-210): the Owner confirms the host key, starts a job with a password login and
// a sudo password, sees the preflight and plan, confirms with step-up and the dangerous-steps flag; the install gets
// a fresh enrollment token. Afterwards no credential or token is in the data directory (database, WAL, files), the
// logs, any API response or a command line on the server.
func TestProvisioningEndToEndKeepsSecretsOut(t *testing.T) {
	t.Parallel()
	ssh := sshtest.New(t, "deploy", "login-pw-91c2", nil, ubuntuWithSudoPassword)
	_, portStr, _ := net.SplitHostPort(ssh.Addr)

	dir := t.TempDir()
	seedDB(t, dir)
	logs := &lockedBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--data-dir", dir, "--public-url", secPublicURL},
			logs, logs, ready)
	}()
	var base string
	select {
	case a := <-ready:
		base = "http://" + a.String()
	case err := <-done:
		t.Fatalf("serve: %v", err)
	case <-time.After(e2eWait):
		t.Fatal("serve did not start")
	}
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	tok, err := os.ReadFile(filepath.Join(dir, "secrets", "setup-token"))
	if err != nil {
		t.Fatal(err)
	}
	var raw strings.Builder
	owner := newSecClient(t, base, nil)
	owner.must(201, "POST", "/api/setup", map[string]string{"token": strings.TrimSpace(string(tok)), "login": "owner",
		"password": secOwnerPass, "platformName": "Acme"})
	owner.must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	call := func(want int, method, path string, body any) secResp {
		r := owner.must(want, method, path, body)
		raw.WriteString(r.raw)
		return r
	}

	var port int
	for _, c := range portStr {
		port = port*10 + int(c-'0')
	}
	key := call(200, "POST", "/api/provisioning/hostkey", map[string]any{"host": "127.0.0.1", "port": port})
	if key.body["match"] != "new" || !strings.HasPrefix(key.body["fingerprint"].(string), "SHA256:") {
		t.Fatalf("hostkey = %s", key.raw)
	}
	start := map[string]any{"host": "127.0.0.1", "port": port, "user": "deploy", "auth": "password",
		"password": "login-pw-91c2", "sudoPassword": "sudo-pw-7f3a"}
	if r := owner.call("POST", "/api/provisioning/jobs", start); r.code != 409 || !strings.Contains(r.raw, "host_key_unconfirmed") {
		t.Fatalf("job before the key was confirmed = %d %s", r.code, r.raw)
	}
	call(201, "POST", "/api/provisioning/known-hosts", map[string]any{"host": "127.0.0.1", "port": port,
		"keyType": key.body["keyType"], "fingerprint": key.body["fingerprint"]})
	job := call(202, "POST", "/api/provisioning/jobs", start)
	id := job.body["id"].(string)
	wait := func(status string) secResp {
		deadline := time.Now().Add(e2eWait)
		for {
			r := call(200, "GET", "/api/provisioning/jobs/"+id, nil)
			if r.body["status"] == status {
				return r
			}
			if s, _ := r.body["status"].(string); s == "failed" || s == "cancelled" || time.Now().After(deadline) {
				t.Fatalf("job = %s, want %s", r.raw, status)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	j := wait("awaiting_confirmation")
	if j.body["privilege"] != "sudo_password" || j.body["preflight"].(map[string]any)["osId"] != "ubuntu" {
		t.Fatalf("checked job = %s", j.raw)
	}
	confirm := "/api/provisioning/jobs/" + id + "/confirm"
	if r := owner.call("POST", confirm, map[string]any{"confirmDangerous": false}); r.code != 409 || !strings.Contains(r.raw, "confirm_dangerous") {
		t.Fatalf("confirm without the dangerous steps = %d %s", r.code, r.raw)
	}
	// KIN-317: the runner's access to Docker, equivalent to root, has a confirmation of its own.
	if r := owner.call("POST", confirm, map[string]any{"confirmDangerous": true}); r.code != 409 || !strings.Contains(r.raw, "confirm_docker_access") {
		t.Fatalf("confirm without the access to Docker = %d %s", r.code, r.raw)
	}
	if r := owner.call("POST", confirm, map[string]any{"confirmDangerous": true, "confirmDockerAccess": true}); r.code != 403 || r.body["scope"] != "provision:"+id {
		t.Fatalf("confirm without step-up = %d %s", r.code, r.raw)
	}
	stepuptest.Covers(t, "POST /api/provisioning/jobs/{id}/confirm", "provision:id")
	owner.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "password", "scope": "provision:" + id,
		"password": secOwnerPass})
	call(202, "POST", confirm, map[string]any{"confirmDangerous": true, "confirmDockerAccess": true})
	j = wait("succeeded")
	if j.body["enrollmentTokenId"] == "" || !strings.Contains(j.raw, "[redacted]") {
		t.Fatalf("finished job = %s", j.raw)
	}
	call(200, "GET", "/api/provisioning/jobs", nil)
	audit := call(200, "GET", "/api/audit?limit=50", nil)
	if !strings.Contains(audit.raw, "provisioning.succeeded") {
		t.Fatalf("audit = %s", audit.raw)
	}

	execs := ssh.Execs()
	install := execs[len(execs)-1]
	token := strings.SplitN(string(install.Stdin), "\n", 3)[1]
	if len(token) < 16 {
		t.Fatalf("no enrollment token on the install's stdin: %q", install.Stdin)
	}
	secrets := []string{"login-pw-91c2", "sudo-pw-7f3a", token}
	stop() // the database is closed and the WAL checkpointed or left on disk: both are scanned
	var stored bytes.Buffer
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			stored.Write(b)
		}
		return nil
	})
	for _, s := range secrets {
		for where, text := range map[string]string{"data directory": stored.String(), "logs": logs.String(), "API responses": raw.String()} {
			if strings.Contains(text, s) {
				t.Errorf("secret %q found in the %s", s[:4]+"…", where)
			}
		}
		for _, e := range execs {
			if strings.Contains(e.Cmd, s) {
				t.Errorf("secret %q on the server's command line", s[:4]+"…")
			}
		}
	}
}
