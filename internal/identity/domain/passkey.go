package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Passkey (WebAuthn discoverable credential) rules, KIN-147. The WebAuthn ceremony itself (CBOR, COSE keys,
// signatures) is verified by an adapter; this file holds the platform's own rules around it.
const (
	// MaxPasskeysPerUser bounds the credentials one account may register.
	MaxPasskeysPerUser = 10
	// maxPasskeyNameLen is the longest passkey name, in characters.
	maxPasskeyNameLen = 64
	// UserHandleLen is the size of the random WebAuthn user handle (the spec's maximum).
	UserHandleLen = 64
	// ChallengeLen is the size of a WebAuthn challenge.
	ChallengeLen = 32
	// RegisterChallengeTTL and LoginChallengeTTL bound how long a ceremony may take.
	RegisterChallengeTTL = 5 * time.Minute
	LoginChallengeTTL    = 2 * time.Minute
	// RecentSignInWindow is how long after signing in a session may register a passkey without re-entering a
	// password (KIN-137 step-up will be the other way).
	RecentSignInWindow = 10 * time.Minute
)

var (
	// ErrPasskeyLimit means the account already has MaxPasskeysPerUser passkeys.
	ErrPasskeyLimit = errors.New("passkey limit reached")
	// ErrPasskeyExists means the authenticator's credential is already registered.
	ErrPasskeyExists = errors.New("passkey already registered")
	// ErrChallengeInvalid covers unknown, expired, used, foreign-session and wrong-purpose challenges alike.
	ErrChallengeInvalid = errors.New("passkey challenge invalid or expired")
	// ErrPasskeyInvalid means the authenticator's response failed WebAuthn verification.
	ErrPasskeyInvalid = errors.New("passkey response invalid")
	// ErrReauthRequired means the session is too old to add a sign-in method without proving identity again.
	ErrReauthRequired = errors.New("recent sign-in required")
	// ErrReauthFailed means the re-entered password was wrong (or the account has none).
	ErrReauthFailed = errors.New("re-authentication failed")
	// ErrPasskeyCloned means an assertion's signature counter did not advance: the key may be cloned (KIN-152).
	ErrPasskeyCloned = errors.New("passkey signature counter did not advance")
	// ErrPasskeysUnavailable means this installation's address does not allow WebAuthn.
	ErrPasskeysUnavailable = errors.New("passkeys unavailable")
)

// Reasons passkeys are unavailable, reported to the client with 409 passkeys_unavailable.
//
//nolint:gosec // G101: reason codes, not credentials
const (
	PasskeyUnavailableNoPublicURL = "no_public_url"   // no --public-url and the page is not http://localhost
	PasskeyUnavailableIPHost      = "ip_host"         // WebAuthn RP IDs are domain names, never IP addresses
	PasskeyUnavailableInsecure    = "insecure_origin" // plain http on anything but localhost is no secure context
)

// PasskeysUnavailableError carries the reason; it matches ErrPasskeysUnavailable with errors.Is.
type PasskeysUnavailableError struct{ Reason string }

func (e *PasskeysUnavailableError) Error() string { return "passkeys unavailable: " + e.Reason }

// Is makes errors.Is(err, ErrPasskeysUnavailable) true.
func (e *PasskeysUnavailableError) Is(target error) bool { return target == ErrPasskeysUnavailable }

// PasskeyName is a user-chosen label for a passkey.
type PasskeyName string

// NewPasskeyName trims and validates 1–64 printable characters.
func NewPasskeyName(s string) (PasskeyName, error) {
	n := strings.TrimSpace(s)
	if n == "" || utf8.RuneCountInString(n) > maxPasskeyNameLen || strings.IndexFunc(n, unicode.IsControl) >= 0 {
		return "", &ValidationError{Field: "name", Code: "passkey_name_format"}
	}
	return PasskeyName(n), nil
}

// Passkey is a registered WebAuthn credential. Key material is the COSE public key; nothing secret is stored.
type Passkey struct {
	ID              string // platform id used in the API
	UserID          string
	CredentialID    []byte
	PublicKey       []byte
	AttestationType string
	SignCount       uint32
	AAGUID          []byte
	Transports      []string
	Attachment      string
	UserVerified    bool
	BackupEligible  bool
	BackupState     bool
	Name            PasskeyName
	CreatedAt       time.Time
	LastUsedAt      time.Time // zero until the first sign-in (KIN-150)
	// SuspectedCloneAt is when sign-in saw a signature counter that did not advance; such a passkey never signs
	// in again (the user revokes it and registers a new one). Zero when never suspected.
	SuspectedCloneAt time.Time
}

// AAGUIDString formats the authenticator model id as a UUID ("" when absent).
func (p Passkey) AAGUIDString() string {
	if len(p.AAGUID) != 16 {
		return ""
	}
	b := p.AAGUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// CheckPasskeyLimit reports ErrPasskeyLimit when an account with count passkeys may not add another.
func CheckPasskeyLimit(count int) error {
	if count >= MaxPasskeysPerUser {
		return ErrPasskeyLimit
	}
	return nil
}

// NewUserHandle returns a random WebAuthn user handle: never the numeric id or the login, so a credential
// reveals nothing about the account.
func NewUserHandle(rnd io.Reader) ([]byte, error) {
	b := make([]byte, UserHandleLen)
	if _, err := io.ReadFull(rnd, b); err != nil {
		return nil, fmt.Errorf("generating user handle: %w", err)
	}
	return b, nil
}

// ChallengePurpose is the ceremony a challenge was issued for; it is never accepted by another one.
type ChallengePurpose string

const (
	PurposeRegister ChallengePurpose = "register"
	PurposeLogin    ChallengePurpose = "login"
	PurposeStepUp   ChallengePurpose = "step_up"
)

// Challenge is a single-use WebAuthn challenge kept server side. The client holds only the opaque id; the store
// keeps its hash.
type Challenge struct {
	IDHash      []byte
	UserID      string // "" for a sign-in challenge (KIN-150)
	SessionHash []byte // session that asked for it; nil for sign-in
	Purpose     ChallengePurpose
	Scope       string // step-up scope (KIN-152); "" otherwise
	Value       []byte
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// NewChallenge issues a challenge of ChallengeLen random bytes and its opaque id.
func NewChallenge(rnd io.Reader, purpose ChallengePurpose, userID string, sessionHash []byte, scope string,
	now time.Time) (string, Challenge, error) {
	var id [32]byte
	if _, err := io.ReadFull(rnd, id[:]); err != nil {
		return "", Challenge{}, fmt.Errorf("generating challenge id: %w", err)
	}
	value := make([]byte, ChallengeLen)
	if _, err := io.ReadFull(rnd, value); err != nil {
		return "", Challenge{}, fmt.Errorf("generating challenge: %w", err)
	}
	ttl := RegisterChallengeTTL
	switch purpose {
	case PurposeLogin:
		ttl = LoginChallengeTTL
	case PurposeStepUp:
		ttl = StepUpChallengeTTL
	case PurposeRegister:
	}
	plain := base64.RawURLEncoding.EncodeToString(id[:])
	return plain, Challenge{IDHash: HashChallengeID(plain), UserID: userID, SessionHash: sessionHash, Purpose: purpose,
		Scope: scope, Value: value, CreatedAt: now, ExpiresAt: now.Add(ttl)}, nil
}

// CheckSignCount applies the WebAuthn signature-counter rule to an assertion: an authenticator that counts must
// report more than the stored value; one that never counts reports 0 every time (most synced passkeys). Anything
// else is ErrPasskeyCloned — the assertion is refused and the stored counter kept.
func CheckSignCount(stored, got uint32) error {
	if got == 0 && stored == 0 {
		return nil
	}
	if got <= stored {
		return ErrPasskeyCloned
	}
	return nil
}

// HashChallengeID is the lookup key for a presented challenge id.
func HashChallengeID(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// RecentSignIn reports whether the session was opened (by any sign-in method) within RecentSignInWindow, which
// is enough to register a passkey without re-entering a password: accounts may have no password at all.
func (s Session) RecentSignIn(now time.Time) bool {
	return !s.CreatedAt.IsZero() && now.Sub(s.CreatedAt) <= RecentSignInWindow
}

// RelyingParty is the WebAuthn RP: its ID (a domain) and the exact origins allowed to use it.
type RelyingParty struct {
	ID      string
	Origins []string
}

// RelyingPartyConfig is what --public-url allows. Fixed is nil without a public URL: then only
// http://localhost pages may use passkeys (For derives that RP). Unavailable is set when the public URL cannot
// host passkeys at all (IP address, plain http).
type RelyingPartyConfig struct {
	Fixed       *RelyingParty
	Unavailable string
}

// NewRelyingParty reads the comma-separated --public-url origins. RP ID = host of the first origin; every other
// secure origin must be that host or a subdomain of it (otherwise browsers reject the RP ID) — a startup error.
// Plain-http secondary origins are left out of the passkey origins (no secure context there).
func NewRelyingParty(publicURL string) (RelyingPartyConfig, error) {
	var origins []*url.URL
	for f := range strings.SplitSeq(publicURL, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		u, err := url.Parse(f)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return RelyingPartyConfig{}, fmt.Errorf("public-url %q: want an absolute http(s) origin", f)
		}
		origins = append(origins, u)
	}
	if len(origins) == 0 {
		return RelyingPartyConfig{}, nil
	}
	first := origins[0]
	id := strings.ToLower(first.Hostname())
	if net.ParseIP(id) != nil {
		return RelyingPartyConfig{Unavailable: PasskeyUnavailableIPHost}, nil
	}
	if !secureOrigin(first) {
		return RelyingPartyConfig{Unavailable: PasskeyUnavailableInsecure}, nil
	}
	rp := RelyingParty{ID: id}
	for _, u := range origins {
		host := strings.ToLower(u.Hostname())
		if host != id && !strings.HasSuffix(host, "."+id) {
			return RelyingPartyConfig{}, fmt.Errorf("public-url %q: passkeys need every origin on %s or its subdomains "+
				"(the passkey RP ID is the host of the first origin)", u.String(), id)
		}
		if !secureOrigin(u) {
			continue
		}
		if o := originOf(u); !slices.Contains(rp.Origins, o) {
			rp.Origins = append(rp.Origins, o)
		}
	}
	return RelyingPartyConfig{Fixed: &rp}, nil
}

// For returns the RP for a request. A configured RP ignores the request entirely. Without a public URL only a
// page on http://localhost, reached directly from this host (loopback peer, no proxy), may use passkeys; the
// Host header is then used solely to pick the localhost port, never to choose another RP ID.
func (c RelyingPartyConfig) For(host string, loopbackPeer bool) (RelyingParty, error) {
	if c.Unavailable != "" {
		return RelyingParty{}, &PasskeysUnavailableError{Reason: c.Unavailable}
	}
	if c.Fixed != nil {
		return *c.Fixed, nil
	}
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	if loopbackPeer && net.ParseIP(h) != nil && net.ParseIP(h).IsLoopback() {
		return RelyingParty{}, &PasskeysUnavailableError{Reason: PasskeyUnavailableIPHost}
	}
	if !loopbackPeer || h != "localhost" {
		return RelyingParty{}, &PasskeysUnavailableError{Reason: PasskeyUnavailableNoPublicURL}
	}
	return RelyingParty{ID: "localhost", Origins: []string{"http://" + strings.ToLower(host)}}, nil
}

func secureOrigin(u *url.URL) bool {
	return u.Scheme == "https" || strings.EqualFold(u.Hostname(), "localhost")
}

// originOf serialises an origin as browsers put it in clientDataJSON: lower-case host, no default port.
func originOf(u *url.URL) string {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host
}
