// Package sshhost reaches servers over SSH (golang.org/x/crypto/ssh) for provisioning (KIN-210). Host keys are
// always verified against the Owner-confirmed one; secrets travel only inside the encrypted session — the sudo
// password and the enrollment token on stdin, never on a command line.
package sshhost

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/tr1gl1de/kindevai/internal/provisioning/app"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

// The scripts are constants compiled into the binary; user values reach them only as validated, quoted arguments
// or on stdin, never spliced into the script text.
var (
	//go:embed scripts/access.sh
	accessScript string
	//go:embed scripts/preflight.sh
	preflightScript string
	//go:embed scripts/install.sh
	installScript string

	PreflightScript = accessScript + preflightScript
	InstallScript   = accessScript + installScript
)

// hostKeyAlgorithms are offered in this order when reading a server's key: the same choice every time, so the key
// the Owner confirms is the one later connections negotiate (they offer only the confirmed type).
var hostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256,
}

// Connector implements app.Connector.
type Connector struct {
	Timeout time.Duration // TCP connect and SSH handshake; default 15 s
	// Dial is the TCP dialer (tests); nil uses net.Dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

var errScanned = errors.New("host key read")

func (c Connector) timeout() time.Duration {
	if c.Timeout <= 0 {
		return 15 * time.Second
	}
	return c.Timeout
}

func (c Connector) dial(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	if c.Dial != nil {
		return c.Dial(ctx, "tcp", addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// handshake runs the SSH handshake on conn, bounded by the timeout and ctx.
func (c Connector) handshake(ctx context.Context, conn net.Conn, addr string, cfg *ssh.ClientConfig) (*ssh.Client, error) {
	_ = conn.SetDeadline(time.Now().Add(c.timeout()))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(cc, chans, reqs), nil
}

// KeyOf is the type and SHA256 fingerprint of a public key.
func KeyOf(k ssh.PublicKey) domain.HostKey {
	return domain.HostKey{Type: k.Type(), Fingerprint: ssh.FingerprintSHA256(k)}
}

// ScanHostKey implements app.Connector: it stops right after the server proves its key, before any login.
func (c Connector) ScanHostKey(ctx context.Context, host string, port int) (domain.HostKey, error) {
	addr := domain.HostPort(host, port)
	conn, err := c.dial(ctx, addr)
	if err != nil {
		return domain.HostKey{}, fmt.Errorf("connecting to %s: %w", addr, err)
	}
	var got *domain.HostKey
	cfg := &ssh.ClientConfig{User: "kindevai", HostKeyAlgorithms: hostKeyAlgorithms,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			hk := KeyOf(k)
			got = &hk
			return errScanned
		}}
	client, err := c.handshake(ctx, conn, addr, cfg)
	if client != nil {
		_ = client.Close()
	}
	if got == nil {
		return domain.HostKey{}, fmt.Errorf("reading the host key of %s: %w", addr, err)
	}
	return *got, nil
}

// algorithmsFor are the host key algorithms that negotiate a key of type t.
func algorithmsFor(t string) []string {
	if t == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{t}
}

// Connect implements app.Connector.
func (c Connector) Connect(ctx context.Context, t domain.Target, cr domain.Credentials, known domain.KnownHost) (app.Host, error) {
	var methods []ssh.AuthMethod
	switch cr.Method {
	case domain.AuthPassword:
		pw := string(cr.Password)
		methods = append(methods, ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
				ans := make([]string, len(qs))
				for i := range ans {
					ans[i] = pw
				}
				return ans, nil
			}))
	case domain.AuthKey:
		var signer ssh.Signer
		var err error
		if len(cr.Passphrase) > 0 {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(cr.PrivateKey, cr.Passphrase)
		} else {
			signer, err = ssh.ParsePrivateKey(cr.PrivateKey)
		}
		if err != nil {
			var missing *ssh.PassphraseMissingError
			if errors.As(err, &missing) {
				return nil, fmt.Errorf("%w: the private key needs its passphrase", domain.ErrAuth)
			}
			return nil, fmt.Errorf("%w: the private key cannot be read (wrong passphrase or format)", domain.ErrAuth)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	default:
		return nil, domain.ErrInvalidCredentials
	}
	mismatch := false
	cfg := &ssh.ClientConfig{User: t.User, Auth: methods, HostKeyAlgorithms: algorithmsFor(known.Key.Type),
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if err := known.Check(KeyOf(k)); err != nil {
				mismatch = true
				return err
			}
			return nil
		}}
	addr := t.Address()
	conn, err := c.dial(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", addr, err)
	}
	client, err := c.handshake(ctx, conn, addr, cfg)
	switch {
	case mismatch:
		return nil, fmt.Errorf("%w: %s", domain.ErrHostKeyMismatch, addr)
	case err != nil && strings.Contains(err.Error(), "unable to authenticate"):
		return nil, fmt.Errorf("%w: %s as %s", domain.ErrAuth, addr, t.User)
	case err != nil:
		// A handshake that ends in "no common algorithm" means the server no longer offers the confirmed key type.
		if strings.Contains(err.Error(), "no common algorithm for host key") {
			return nil, fmt.Errorf("%w: %s no longer offers a %s key", domain.ErrHostKeyMismatch, addr, known.Key.Type)
		}
		return nil, fmt.Errorf("connecting to %s: %w", addr, err)
	}
	return &Host{client: client, creds: cr}, nil
}

// Host is a logged-in server (app.Host).
type Host struct {
	client *ssh.Client
	creds  domain.Credentials
	priv   domain.Privilege
}

// Close ends the connection.
func (h *Host) Close() error { return h.client.Close() }

// maxOutput bounds what a command may print before it is cut off.
const maxOutput = 256 << 10

type limitedBuffer struct {
	bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// hangUpAfter is how long a cancelled command has to end before the connection is closed under it.
const hangUpAfter = time.Second

// exec runs cmd with stdin; stdout goes to out. The session is killed when ctx ends; a server that no longer answers
// cannot confirm that, so the connection is closed too (KIN-635) and nothing waits for TCP to give up.
func (h *Host) exec(ctx context.Context, cmd string, stdin io.Reader, out io.Writer) error {
	// Registered first: opening the session and sending the signal can block on a dead connection as well.
	hangUp := context.AfterFunc(ctx, func() { time.AfterFunc(hangUpAfter, func() { _ = h.client.Close() }) })
	defer hangUp()
	s, err := h.client.NewSession()
	if err != nil {
		return fmt.Errorf("opening an SSH session: %w", err)
	}
	defer s.Close()
	var errBuf limitedBuffer
	s.Stdin, s.Stdout, s.Stderr = stdin, out, &errBuf
	stop := context.AfterFunc(ctx, func() { _ = s.Signal(ssh.SIGKILL); _ = s.Close() })
	defer stop()
	if err := s.Run(cmd); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%w (the command is stopped on the server by its own timeout)", ctx.Err())
		}
		msg := domain.Scrub(lastLines(errBuf.String(), 5), h.creds.Secrets())
		return fmt.Errorf("%w: %s", err, msg)
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// Quote single-quotes s for a POSIX shell.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// asRoot is the command line that runs script as root with args, and the stdin prefix it needs: the sudo password
// line for sudo with a password (-k: always asked, so the line is never left over for the script; -p ”: no prompt).
//
// The script runs under the server's own `timeout`, so it ends there too when the Control Plane gives up (closing
// the SSH session does not stop a command without a terminal).
func (h *Host) asRoot(ctx context.Context, script string, args ...string) (string, []byte) {
	limit := 20 * time.Minute
	if d, ok := ctx.Deadline(); ok {
		limit = time.Until(d) - 15*time.Second
	}
	cmd := fmt.Sprintf("timeout -k 15 %d sh -c ", max(int(limit/time.Second), 1)) + Quote(script) + " kindevai"
	for _, a := range args {
		cmd += " " + Quote(a)
	}
	switch h.priv {
	case domain.PrivSudo:
		return "sudo -n -- " + cmd, nil
	case domain.PrivSudoPassword:
		return "sudo -k -S -p '' -- " + cmd, append(append([]byte(nil), h.creds.SudoPasswordFor()...), '\n')
	default:
		return cmd, nil
	}
}

// Privilege implements app.Host.
func (h *Host) Privilege(ctx context.Context) (domain.Privilege, error) {
	var out limitedBuffer
	if err := h.exec(ctx, "id -u", nil, &out); err != nil {
		return "", fmt.Errorf("running id: %w", err)
	}
	if strings.TrimSpace(out.String()) == "0" {
		h.priv = domain.PrivRoot
		return h.priv, nil
	}
	if h.exec(ctx, "sudo -n true", nil, io.Discard) == nil {
		h.priv = domain.PrivSudo
		return h.priv, nil
	}
	pw := h.creds.SudoPasswordFor()
	if len(pw) == 0 {
		return "", fmt.Errorf("%w: sudo asks for a password; give the sudo password", domain.ErrNoRoot)
	}
	in := append(append([]byte(nil), pw...), '\n')
	defer clear(in)
	if err := h.exec(ctx, "sudo -k -S -p '' -- true", bytes.NewReader(in), io.Discard); err != nil {
		return "", fmt.Errorf("%w: sudo refused the password or the user may not use sudo", domain.ErrNoRoot)
	}
	h.priv = domain.PrivSudoPassword
	return h.priv, nil
}

// Preflight implements app.Host.
func (h *Host) Preflight(ctx context.Context) (string, error) {
	cmd, in := h.asRoot(ctx, PreflightScript)
	defer clear(in)
	var out limitedBuffer
	if err := h.exec(ctx, cmd, bytes.NewReader(in), &out); err != nil {
		return "", fmt.Errorf("running the preflight: %w", err)
	}
	return out.String(), nil
}

var (
	urlRe     = regexp.MustCompile(`^https?://[A-Za-z0-9.:\[\]-]+(/[A-Za-z0-9._~/-]*)?$`)
	versionRe = regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+)?$`)
	pkgsRe    = regexp.MustCompile(`^([a-z0-9][a-z0-9.+-]*( [a-z0-9][a-z0-9.+-]*)*)?$`)
)

// Install implements app.Host: stdin carries the sudo password line (if any), the token line, then the installer.
func (h *Host) Install(ctx context.Context, in app.InstallInput, line func(string)) error {
	switch {
	case !urlRe.MatchString(in.Server):
		return fmt.Errorf("the Control Plane URL %q cannot be passed to the installer", in.Server)
	case !versionRe.MatchString(in.Version), !pkgsRe.MatchString(in.Packages), bytes.ContainsAny(in.Token, "\r\n"):
		return errors.New("invalid install input")
	}
	enroll := "no"
	if in.Token != nil {
		enroll = "yes"
	}
	dockerAccess := "no"
	if in.DockerAccess {
		dockerAccess = "yes"
	}
	cmd, prefix := h.asRoot(ctx, InstallScript, in.Server, in.Version, in.Packages, enroll, dockerAccess)
	stdin := make([]byte, 0, len(prefix)+len(in.Token)+1+len(in.Installer))
	stdin = append(append(append(append(stdin, prefix...), in.Token...), '\n'), in.Installer...)
	defer clear(stdin)
	defer clear(prefix)
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 4096), 64<<10)
		for sc.Scan() {
			line(sc.Text())
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	err := h.exec(ctx, cmd, bytes.NewReader(stdin), pw)
	_ = pw.Close()
	<-done
	if err != nil {
		return fmt.Errorf("installing: %w", err)
	}
	return nil
}
