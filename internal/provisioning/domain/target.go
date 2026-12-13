// Package domain is the provisioning context (KIN-210, KB KIN-A-30 §4): connecting to a customer's Ubuntu/Debian
// server over SSH, checking it (preflight), showing a plan and installing Docker and the Kindevai runner there.
// SSH credentials live only in memory for the duration of one job (KIN-A-31 §9): no type here can be stored.
package domain

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// Domain errors.
var (
	ErrInvalidTarget      = errors.New("invalid provisioning target")
	ErrInvalidCredentials = errors.New("invalid SSH credentials")
	ErrInvalidHostKey     = errors.New("invalid host key fingerprint")
	ErrHostKeyUnknown     = errors.New("the server's host key has not been confirmed")
	ErrHostKeyMismatch    = errors.New("the server's host key does not match the confirmed one")
	ErrNotFound           = errors.New("not found")
	ErrJobState           = errors.New("the provisioning job is not in a state that allows this")
	ErrDangerousNotOK     = errors.New("the plan has steps that change the system; confirm them separately")
	ErrDockerAccessNotOK  = errors.New("the plan gives the runner access to Docker, which is equivalent to root on the server; confirm it separately")
	ErrUnsupportedHost    = errors.New("the server is not supported")
	ErrBusy               = errors.New("too many provisioning jobs are running")
	ErrAuth               = errors.New("the SSH login was refused")
	ErrNoRoot             = errors.New("the user cannot get root: neither root, nor sudo")
	ErrForbidden          = errors.New("only the Owner provisions servers")
	ErrNoServerURL        = errors.New("the Control Plane has no public URL (--public-url) for the runner to connect to")
)

// DefaultPort is the SSH port used when none is given.
const DefaultPort = 22

var (
	hostnameRe = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.?$`)
	// userRe is the portable POSIX user name set (Debian's useradd default), so a login never needs quoting.
	userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
)

// Target is the server to provision: an address (IPv4, IPv6 or a DNS name), the SSH port and the login user.
type Target struct {
	Host string // normalised: an IP in canonical form (IPv6 without brackets) or a lower-case host name
	Port int
	User string
}

// NewTarget validates and normalises a target. A bracketed IPv6 address ("[::1]") is accepted; port 0 means 22.
func NewTarget(host string, port int, user string) (Target, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return Target{}, err
	}
	if port == 0 {
		port = DefaultPort
	}
	if port < 1 || port > 65535 {
		return Target{}, fmt.Errorf("%w: port must be 1-65535", ErrInvalidTarget)
	}
	if !userRe.MatchString(user) {
		return Target{}, fmt.Errorf("%w: user must be a plain login name", ErrInvalidTarget)
	}
	return Target{Host: h, Port: port, User: user}, nil
}

// NormalizeHost validates an address: an IPv4/IPv6 literal (brackets allowed) or a DNS name.
func NormalizeHost(host string) (string, error) {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
		ip := net.ParseIP(h)
		if ip == nil || ip.To4() != nil && !strings.Contains(h, ":") {
			return "", fmt.Errorf("%w: brackets are only for IPv6 addresses", ErrInvalidTarget)
		}
	}
	if strings.Contains(h, "%") {
		return "", fmt.Errorf("%w: zoned IPv6 addresses are not supported", ErrInvalidTarget)
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.IsUnspecified() || ip.IsMulticast() {
			return "", fmt.Errorf("%w: not a host address", ErrInvalidTarget)
		}
		return ip.String(), nil
	}
	if len(h) == 0 || len(h) > 253 || !hostnameRe.MatchString(h) {
		return "", fmt.Errorf("%w: host must be an IPv4/IPv6 address or a DNS name", ErrInvalidTarget)
	}
	return strings.TrimSuffix(strings.ToLower(h), "."), nil
}

// Address is host:port for dialing (IPv6 in brackets).
func (t Target) Address() string { return HostPort(t.Host, t.Port) }

// HostPort joins a normalised host and a port.
func HostPort(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

// String is user@host:port, for logs and the audit log; it holds no secret.
func (t Target) String() string { return t.User + "@" + t.Address() }
