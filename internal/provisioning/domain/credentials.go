package domain

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
)

// AuthMethod is how the job logs in.
type AuthMethod string

// Auth methods. An SSH agent is not offered: the Control Plane is a server process with no agent of its own.
const (
	AuthPassword AuthMethod = "password"
	AuthKey      AuthMethod = "key"
)

// MaxSecretLen bounds a password or passphrase; MaxKeyLen bounds a PEM/OpenSSH private key.
const (
	MinSecretLen = 4 // shorter values could not be scrubbed from output without mangling it
	MaxSecretLen = 1024
	MaxKeyLen    = 12 << 10
)

// Credentials are the SSH login and the sudo password of one job. They exist only in memory: no field is ever
// stored, sent to the outbox, logged or returned (String, GoString, LogValue and MarshalJSON hide them all), and
// Wipe clears them when the job no longer needs them.
type Credentials struct {
	Method       AuthMethod
	Password     []byte // AuthPassword
	PrivateKey   []byte // AuthKey: PEM or OpenSSH format
	Passphrase   []byte // AuthKey: optional, for an encrypted key
	SudoPassword []byte // optional: a non-root user whose sudo asks for a password
}

// NewCredentials validates the combination of fields for method.
func NewCredentials(method AuthMethod, password, privateKey, passphrase, sudoPassword string) (Credentials, error) {
	c := Credentials{Method: method}
	switch method {
	case AuthPassword:
		if password == "" || privateKey != "" || passphrase != "" {
			return Credentials{}, fmt.Errorf("%w: password login takes a password only", ErrInvalidCredentials)
		}
		c.Password = []byte(password)
	case AuthKey:
		if privateKey == "" || password != "" {
			return Credentials{}, fmt.Errorf("%w: key login takes a private key (and its passphrase)", ErrInvalidCredentials)
		}
		if len(privateKey) > MaxKeyLen || !strings.Contains(privateKey, "PRIVATE KEY") {
			return Credentials{}, fmt.Errorf("%w: not a PEM or OpenSSH private key", ErrInvalidCredentials)
		}
		c.PrivateKey, c.Passphrase = []byte(privateKey), []byte(passphrase)
	default:
		return Credentials{}, fmt.Errorf("%w: unknown login method", ErrInvalidCredentials)
	}
	for _, s := range []string{password, passphrase, sudoPassword} {
		if s != "" && len(s) < MinSecretLen {
			return Credentials{}, fmt.Errorf("%w: a password must have at least %d characters", ErrInvalidCredentials, MinSecretLen)
		}
		if len(s) > MaxSecretLen || strings.ContainsAny(s, "\r\n\x00") {
			return Credentials{}, fmt.Errorf("%w: a password must be one line of at most %d bytes", ErrInvalidCredentials, MaxSecretLen)
		}
	}
	if sudoPassword != "" {
		c.SudoPassword = []byte(sudoPassword)
	}
	return c, nil
}

// SudoPasswordFor is the password sudo asks for: the explicit sudo password, else the login password (the usual
// case for a password login), else none.
func (c Credentials) SudoPasswordFor() []byte {
	if len(c.SudoPassword) > 0 {
		return c.SudoPassword
	}
	if c.Method == AuthPassword {
		return c.Password
	}
	return nil
}

// Secrets lists every secret value, so output can be scrubbed of them before it is kept or shown. A private key is
// also listed line by line, since output is scrubbed one line at a time.
func (c Credentials) Secrets() [][]byte {
	var out [][]byte
	for _, s := range [][]byte{c.Password, c.PrivateKey, c.Passphrase, c.SudoPassword} {
		if len(s) > 0 {
			out = append(out, s)
		}
	}
	for _, l := range bytes.Split(c.PrivateKey, []byte("\n")) {
		if l = bytes.TrimSpace(l); len(l) >= 16 && !bytes.HasPrefix(l, []byte("-----")) {
			out = append(out, l)
		}
	}
	return out
}

// Wipe overwrites the secrets in place and drops them.
func (c *Credentials) Wipe() {
	for _, s := range [][]byte{c.Password, c.PrivateKey, c.Passphrase, c.SudoPassword} {
		clear(s)
	}
	c.Password, c.PrivateKey, c.Passphrase, c.SudoPassword = nil, nil, nil, nil
}

const hidden = "[credentials hidden]"

// String hides the secrets.
func (c Credentials) String() string { return hidden }

// GoString hides the secrets (%#v).
func (c Credentials) GoString() string { return hidden }

// LogValue hides the secrets in slog.
func (c Credentials) LogValue() slog.Value { return slog.StringValue(hidden) }

// MarshalJSON hides the secrets.
func (c Credentials) MarshalJSON() ([]byte, error) { return []byte(`"` + hidden + `"`), nil }

// Scrub replaces every occurrence of a secret in s, so command output can be kept and shown.
func Scrub(s string, secrets [][]byte) string {
	for _, x := range secrets {
		if len(x) >= 4 {
			s = strings.ReplaceAll(s, string(x), "[redacted]")
		}
	}
	return s
}
