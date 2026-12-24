package sshhost_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sshhost/sshtest"
	"github.com/tr1gl1de/kindevai/internal/provisioning/app"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

func known(t *testing.T, s *sshtest.Server) domain.KnownHost {
	t.Helper()
	kh, err := domain.NewKnownHost("127.0.0.1", s.Port(), sshhost.KeyOf(s.Key.PublicKey()), "u1", testNow)
	if err != nil {
		t.Fatal(err)
	}
	return kh
}

func target(t *testing.T, s *sshtest.Server, user string) domain.Target {
	t.Helper()
	tg, err := domain.NewTarget("127.0.0.1", s.Port(), user)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

// sudoHost answers like Ubuntu for a non-root user whose sudo needs password "sudo-pw".
func sudoHost(cmd string, in []byte) (string, uint32) {
	switch {
	case cmd == "id -u":
		return "1000\n", 0
	case cmd == "sudo -n true":
		return "", 1
	case strings.HasPrefix(cmd, "sudo -k -S -p '' -- ") && bytes.HasPrefix(in, []byte("sudo-pw\n")):
		if strings.Contains(cmd, "provisioning install") {
			return "kindevai: installing the runner\nkindevai: provisioning finished\n", 0
		}
		return "end=ok\n", 0
	default:
		return "sudo: incorrect password\n", 1
	}
}

func TestScanAndHostKeyVerification(t *testing.T) {
	t.Parallel()
	s := sshtest.New(t, "deploy", "pass", nil, sudoHost)
	got, err := (sshhost.Connector{}).ScanHostKey(t.Context(), "127.0.0.1", s.Port())
	if err != nil || got != sshhost.KeyOf(s.Key.PublicKey()) || !strings.HasPrefix(got.Fingerprint, "SHA256:") {
		t.Fatalf("scan = %+v, %v", got, err)
	}
	creds, _ := domain.NewCredentials(domain.AuthPassword, "pass", "", "", "")
	wrong := known(t, s)
	wrong.Key.Fingerprint = "SHA256:AAAAg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8"
	if _, err := (sshhost.Connector{}).Connect(t.Context(), target(t, s, "deploy"), creds, wrong); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("connect with another key confirmed: %v", err)
	}
	other := known(t, s)
	other.Key.Type = ssh.KeyAlgoECDSA256 // the server has no key of the confirmed type any more
	if _, err := (sshhost.Connector{}).Connect(t.Context(), target(t, s, "deploy"), creds, other); !errors.Is(err, domain.ErrHostKeyMismatch) {
		t.Fatalf("connect with another key type confirmed: %v", err)
	}
	if len(s.Execs()) != 0 {
		t.Fatal("a command ran on a host whose key did not match")
	}
}

func TestAuthModes(t *testing.T) {
	t.Parallel()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(pub)
	plain, _ := ssh.MarshalPrivateKey(priv, "")
	enc, _ := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("key-phrase"))
	s := sshtest.New(t, "deploy", "login-pw", sshPub, sudoHost)
	cases := []struct {
		name                  string
		method                domain.AuthMethod
		pw, key, phrase, sudo string
		err                   error
	}{
		{"password", domain.AuthPassword, "login-pw", "", "", "", nil},
		{"wrong password", domain.AuthPassword, "nope", "", "", "", domain.ErrAuth},
		{"key", domain.AuthKey, "", string(pem.EncodeToMemory(plain)), "", "", nil},
		{"key with passphrase", domain.AuthKey, "", string(pem.EncodeToMemory(enc)), "key-phrase", "", nil},
		{"key without its passphrase", domain.AuthKey, "", string(pem.EncodeToMemory(enc)), "", "", domain.ErrAuth},
		{"key with a wrong passphrase", domain.AuthKey, "", string(pem.EncodeToMemory(enc)), "bad-phrase", "", domain.ErrAuth},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cr, err := domain.NewCredentials(c.method, c.pw, c.key, c.phrase, c.sudo)
			if err != nil {
				t.Fatal(err)
			}
			h, err := (sshhost.Connector{}).Connect(t.Context(), target(t, s, "deploy"), cr, known(t, s))
			if c.err != nil {
				if !errors.Is(err, c.err) {
					t.Fatalf("err = %v, want %v", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = h.Close()
		})
	}
}

func connect(t *testing.T, s *sshtest.Server, user, sudoPW string) app.Host {
	t.Helper()
	cr, _ := domain.NewCredentials(domain.AuthPassword, "login-pw", "", "", sudoPW)
	h, err := (sshhost.Connector{}).Connect(t.Context(), target(t, s, user), cr, known(t, s))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestPrivilege(t *testing.T) {
	t.Parallel()
	root := sshtest.New(t, "root", "login-pw", nil, func(cmd string, _ []byte) (string, uint32) { return "0\n", 0 })
	if p, err := connect(t, root, "root", "").Privilege(t.Context()); err != nil || p != domain.PrivRoot {
		t.Fatalf("root: %s %v", p, err)
	}
	nopw := sshtest.New(t, "deploy", "login-pw", nil, func(cmd string, _ []byte) (string, uint32) {
		if cmd == "id -u" {
			return "1000\n", 0
		}
		return "", 0
	})
	if p, err := connect(t, nopw, "deploy", "").Privilege(t.Context()); err != nil || p != domain.PrivSudo {
		t.Fatalf("sudo NOPASSWD: %s %v", p, err)
	}
	pw := sshtest.New(t, "deploy", "login-pw", nil, sudoHost)
	if p, err := connect(t, pw, "deploy", "sudo-pw").Privilege(t.Context()); err != nil || p != domain.PrivSudoPassword {
		t.Fatalf("sudo password: %s %v", p, err)
	}
	if _, err := connect(t, pw, "deploy", "wrong").Privilege(t.Context()); !errors.Is(err, domain.ErrNoRoot) {
		t.Fatalf("wrong sudo password: %v", err)
	}
}

// Secrets never appear on a command line: the sudo password and the token go on stdin, in this order.
func TestPreflightAndInstallKeepSecretsOffArgv(t *testing.T) {
	t.Parallel()
	s := sshtest.New(t, "deploy", "login-pw", nil, sudoHost)
	h := connect(t, s, "deploy", "sudo-pw")
	if _, err := h.Privilege(t.Context()); err != nil {
		t.Fatal(err)
	}
	if out, err := h.Preflight(t.Context()); err != nil || out != "end=ok\n" {
		t.Fatalf("preflight = %q, %v", out, err)
	}
	var lines []string
	in := app.InstallInput{Server: "https://cp.example.com", Version: "v1.4.0", Packages: "git docker.io",
		DockerAccess: true, Token: []byte("enroll-token-xyz"), Installer: []byte("#!/bin/sh\necho installer\n")}
	if err := h.Install(t.Context(), in, func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[1] != "kindevai: provisioning finished" {
		t.Fatalf("lines = %q", lines)
	}
	last := s.Execs()[len(s.Execs())-1]
	if want := "sudo-pw\nenroll-token-xyz\n#!/bin/sh\necho installer\n"; string(last.Stdin) != want {
		t.Fatalf("install stdin = %q, want %q", last.Stdin, want)
	}
	if !strings.Contains(last.Cmd, "'https://cp.example.com' 'v1.4.0' 'git docker.io' 'yes' 'yes'") {
		t.Fatalf("install command = %q", last.Cmd)
	}
	for _, e := range s.Execs() {
		for _, secret := range []string{"login-pw", "sudo-pw", "enroll-token-xyz"} {
			if strings.Contains(e.Cmd, secret) {
				t.Fatalf("secret %q on the command line %q", secret, e.Cmd)
			}
		}
	}
	bad := in
	bad.Server = "https://x.example.com/$(reboot)"
	if err := h.Install(t.Context(), bad, func(string) {}); err == nil {
		t.Fatal("a server URL with shell syntax was accepted")
	}
}

func TestQuote(t *testing.T) {
	t.Parallel()
	if got := sshhost.Quote("it's"); got != `'it'\''s'` {
		t.Fatalf("Quote = %s", got)
	}
}

var testNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// lostConn is a connection to a server that vanishes without closing it: once lost, nothing sent arrives, so nothing
// more comes back.
type lostConn struct {
	net.Conn
	lost *atomic.Bool
}

func (c lostConn) Write(p []byte) (int, error) {
	if c.lost.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// KIN-635: cancelling (or timing out) a job ends the command also when the server no longer answers, instead of
// waiting for TCP to give up with the job's slot and credentials held.
func TestCancelReturnsWhenTheServerStopsAnswering(t *testing.T) {
	t.Parallel()
	var lost atomic.Bool
	running, release := make(chan struct{}), make(chan struct{})
	s := sshtest.New(t, "deploy", "login-pw", nil, func(string, []byte) (string, uint32) {
		lost.Store(true)
		close(running)
		<-release
		return "", 0
	})
	t.Cleanup(func() { close(release) }) // before the server's cleanup waits for its handlers
	conn := sshhost.Connector{Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		c, err := d.DialContext(ctx, network, addr)
		return lostConn{c, &lost}, err
	}}
	cr, _ := domain.NewCredentials(domain.AuthPassword, "login-pw", "", "", "")
	h, err := conn.Connect(t.Context(), target(t, s, "deploy"), cr, known(t, s))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.Privilege(ctx)
		done <- err
	}()
	<-running
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		_ = h.Close()
		t.Fatal("the command still waits for a server that is gone")
	}
}
