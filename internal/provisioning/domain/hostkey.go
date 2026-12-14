package domain

import (
	"fmt"
	"regexp"
	"time"
)

// HostKey is the key a server presented: its algorithm and SHA256 fingerprint ("SHA256:<base64>", as ssh-keygen -l
// prints it), so the Owner can compare it with the server's own `ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub`.
type HostKey struct {
	Type        string // e.g. ssh-ed25519
	Fingerprint string
}

var (
	fingerprintRe = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	keyTypeRe     = regexp.MustCompile(`^[a-z0-9@.-]{3,64}$`)
)

// NewHostKey validates a key type and fingerprint.
func NewHostKey(keyType, fingerprint string) (HostKey, error) {
	if !keyTypeRe.MatchString(keyType) || !fingerprintRe.MatchString(fingerprint) {
		return HostKey{}, ErrInvalidHostKey
	}
	return HostKey{Type: keyType, Fingerprint: fingerprint}, nil
}

// KnownHost is a host key the Owner confirmed for host:port (trust on first use, with confirmation). Later
// connections accept only this key type and fingerprint; a different key is refused, never silently replaced.
type KnownHost struct {
	Host        string
	Port        int
	Key         HostKey
	ConfirmedBy string
	ConfirmedAt time.Time
}

// NewKnownHost records the Owner's confirmation of key for host:port.
func NewKnownHost(host string, port int, key HostKey, by string, at time.Time) (KnownHost, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return KnownHost{}, err
	}
	if port == 0 {
		port = DefaultPort
	}
	if port < 1 || port > 65535 {
		return KnownHost{}, fmt.Errorf("%w: port must be 1-65535", ErrInvalidTarget)
	}
	if _, err := NewHostKey(key.Type, key.Fingerprint); err != nil {
		return KnownHost{}, err
	}
	return KnownHost{Host: h, Port: port, Key: key, ConfirmedBy: by, ConfirmedAt: at.UTC()}, nil
}

// Check compares the key a server presents now with the confirmed one.
func (k KnownHost) Check(presented HostKey) error {
	if presented.Type != k.Key.Type || presented.Fingerprint != k.Key.Fingerprint {
		return fmt.Errorf("%w: expected %s %s, got %s %s", ErrHostKeyMismatch, k.Key.Type, k.Key.Fingerprint,
			presented.Type, presented.Fingerprint)
	}
	return nil
}
