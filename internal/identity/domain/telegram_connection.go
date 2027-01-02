package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// How the bot reaches the Telegram Bot API: when it asks for updates and through which proxy. The Owner changes it
// in the panel and the running poller and sender pick it up without a restart. The proxy is used for the Bot API
// only, never for the platform's other outgoing calls.

// UpdateMode says when the bot long-polls getUpdates.
type UpdateMode string

const (
	// UpdateOnDemand polls only while something waits for an answer in Telegram (a confirmation, a decision).
	UpdateOnDemand UpdateMode = "on_demand"
	// UpdateAlways keeps one long poll open all the time.
	UpdateAlways UpdateMode = "always"
)

// NewUpdateMode validates an update mode.
func NewUpdateMode(s string) (UpdateMode, error) {
	switch m := UpdateMode(s); m {
	case UpdateOnDemand, UpdateAlways:
		return m, nil
	}
	return "", &ValidationError{Field: "updateMode", Code: "update_mode"}
}

// ProxyScheme is the kind of proxy.
type ProxyScheme string

// Supported proxies.
const (
	ProxyHTTP   ProxyScheme = "http"
	ProxyHTTPS  ProxyScheme = "https"
	ProxySOCKS5 ProxyScheme = "socks5"
)

// ProxyAddress is where the proxy listens. It never holds credentials (those are ProxyCredentials, kept in the
// vault), so it may be stored in plain text, shown and logged. The zero value means "no proxy".
type ProxyAddress struct {
	Scheme ProxyScheme
	Host   string // lower-case DNS name or IP literal, without brackets
	Port   int
}

// maxProxyURLLen caps the input before parsing: scheme, a DNS name of at most 253 bytes and a port.
const maxProxyURLLen = 270

var proxyHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

func invalidProxy(code string) error { return &ValidationError{Field: "proxyUrl", Code: code} }

// NewProxyAddress validates "<scheme>://<host>:<port>": scheme http, https or socks5, a DNS name or an IP, an explicit
// port 1–65535; a login, path, query or fragment is refused (the login and password are separate fields). The errors
// never repeat the input: someone may have pasted a URL with a password.
func NewProxyAddress(raw string) (ProxyAddress, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ProxyAddress{}, invalidProxy("proxy_url_required")
	}
	if len(s) > maxProxyURLLen || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return ProxyAddress{}, invalidProxy("proxy_url_format")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Opaque != "" || !strings.Contains(s, "://") {
		return ProxyAddress{}, invalidProxy("proxy_url_format")
	}
	scheme := ProxyScheme(strings.ToLower(u.Scheme))
	if scheme != ProxyHTTP && scheme != ProxyHTTPS && scheme != ProxySOCKS5 {
		return ProxyAddress{}, invalidProxy("proxy_scheme")
	}
	switch {
	case u.User != nil:
		return ProxyAddress{}, invalidProxy("proxy_url_credentials")
	case u.Path != "" && u.Path != "/":
		return ProxyAddress{}, invalidProxy("proxy_url_path")
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s, "#"):
		return ProxyAddress{}, invalidProxy("proxy_url_query")
	}
	host := strings.ToLower(u.Hostname())
	if _, ipErr := netip.ParseAddr(host); ipErr != nil && (len(host) > 253 || !proxyHostRe.MatchString(host)) {
		return ProxyAddress{}, invalidProxy("proxy_host")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return ProxyAddress{}, invalidProxy("proxy_port")
	}
	return ProxyAddress{Scheme: scheme, Host: host, Port: port}, nil
}

// IsZero reports "no proxy".
func (a ProxyAddress) IsZero() bool { return a == ProxyAddress{} }

// HostPort is "host:port" (an IPv6 literal in brackets).
func (a ProxyAddress) HostPort() string { return net.JoinHostPort(a.Host, strconv.Itoa(a.Port)) }

// String is the proxy as it is shown and logged: "<scheme>://<host>:<port>", "" without a proxy. There are no
// credentials in it by construction.
func (a ProxyAddress) String() string {
	if a.IsZero() {
		return ""
	}
	return string(a.Scheme) + "://" + a.HostPort()
}

const redactedCredentials = "[redacted]"

// maxProxyCredentialLen is the limit of SOCKS5 username/password authentication (RFC 1929).
const maxProxyCredentialLen = 255

// ProxyCredentials are the proxy's login and password. Both are secret: they live in the encrypted vault, are never
// returned by the API and print as "[redacted]" wherever they are formatted, logged or marshalled.
type ProxyCredentials struct {
	Username string
	Password string
}

// NewProxyCredentials validates a proxy login (required, no ':', which HTTP Basic cannot carry) and password (may be
// empty); each at most 255 bytes without control characters. The password is taken as typed.
func NewProxyCredentials(username, password string) (ProxyCredentials, error) {
	u := strings.TrimSpace(username)
	bad := func(s string) bool {
		return len(s) > maxProxyCredentialLen || strings.ContainsFunc(s, unicode.IsControl)
	}
	switch {
	case u == "":
		return ProxyCredentials{}, &ValidationError{Field: "proxyUsername", Code: "proxy_username_required"}
	case bad(u) || strings.Contains(u, ":"):
		return ProxyCredentials{}, &ValidationError{Field: "proxyUsername", Code: "proxy_username_format"}
	case bad(password):
		return ProxyCredentials{}, &ValidationError{Field: "proxyPassword", Code: "proxy_password_format"}
	}
	return ProxyCredentials{Username: u, Password: password}, nil
}

// IsZero reports unset credentials.
func (c ProxyCredentials) IsZero() bool { return c == ProxyCredentials{} }

func (ProxyCredentials) String() string             { return redactedCredentials }
func (ProxyCredentials) GoString() string           { return redactedCredentials }
func (ProxyCredentials) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redactedCredentials)) }
func (ProxyCredentials) LogValue() slog.Value       { return slog.StringValue(redactedCredentials) }
func (ProxyCredentials) MarshalJSON() ([]byte, error) {
	return []byte(`"` + redactedCredentials + `"`), nil
}
func (ProxyCredentials) MarshalText() ([]byte, error) { return []byte(redactedCredentials), nil }

type proxyCredentialsWire struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Encode is the one deliberate way out: the plaintext that goes into the vault (and nowhere else).
func (c ProxyCredentials) Encode() string {
	b, _ := json.Marshal(proxyCredentialsWire(c)) //nolint:gosec // G117: the vault plaintext is the point; two strings cannot fail
	return string(b)
}

// ParseProxyCredentials reads what Encode wrote; its error never repeats the input.
func ParseProxyCredentials(encoded string) (ProxyCredentials, error) {
	var w proxyCredentialsWire
	if err := json.Unmarshal([]byte(encoded), &w); err != nil || w.Username == "" {
		return ProxyCredentials{}, errors.New("stored proxy credentials are malformed")
	}
	return ProxyCredentials(w), nil
}

// TelegramConnection is the stored connection setting. Generation grows by one with every saved change (of the
// mode, the proxy or its credentials), so a running client knows when to rebuild its transport.
type TelegramConnection struct {
	Mode       UpdateMode
	Proxy      ProxyAddress // zero: direct
	Generation int64
}

// DefaultTelegramConnection is what applies until the Owner saves anything: poll on demand, no proxy.
func DefaultTelegramConnection() TelegramConnection {
	return TelegramConnection{Mode: UpdateOnDemand}
}

// CheckState is the state of a connection check.
type CheckState string

// Connection check states.
const (
	CheckPending CheckState = "pending"
	CheckOK      CheckState = "ok"
	CheckFailed  CheckState = "failed"
)

// CheckReason says why a connection check failed. It is a closed set of codes the UI translates: free text from
// the network (which may quote a proxy URL) is never stored.
type CheckReason string

// Connection check failure reasons.
const (
	CheckReasonProxyUnreachable CheckReason = "proxy_unreachable"  // the proxy does not answer
	CheckReasonProxyAuthFailed  CheckReason = "proxy_auth_failed"  // the proxy refused the login or password
	CheckReasonTimeout          CheckReason = "timeout"            // no answer in time
	CheckReasonConflict         CheckReason = "conflict"           // 409: someone else reads this bot's updates
	CheckReasonBotTokenRejected CheckReason = "bot_token_rejected" //nolint:gosec // G101: a reason code (401: Telegram does not accept the bot token)
	CheckReasonNotConfigured    CheckReason = "not_configured"     // no bot token stored yet
	CheckReasonNetwork          CheckReason = "network"            // Telegram is unreachable for another reason
	CheckReasonExpired          CheckReason = "expired"            // the check was never finished (see ConnectionCheckTimeout)
	CheckReasonUnknown          CheckReason = "unknown"
)

// CheckReasons are every failure reason.
var CheckReasons = []CheckReason{CheckReasonProxyUnreachable, CheckReasonProxyAuthFailed, CheckReasonTimeout,
	CheckReasonConflict, CheckReasonBotTokenRejected, CheckReasonNotConfigured, CheckReasonNetwork, CheckReasonExpired,
	CheckReasonUnknown}

// ConnectionCheckTimeout is how long a requested check may stay pending: until then a repeated request returns the
// running check instead of queueing another, after it the check counts as failed (CheckReasonExpired).
const ConnectionCheckTimeout = 2 * time.Minute

// ConnectionCheck is one "check connection" run: getMe through the current settings, made by the outbox worker.
type ConnectionCheck struct {
	ID          string
	State       CheckState
	Reason      CheckReason // only when failed
	BotUsername string      // only when ok: who answered getMe
	Generation  int64       // the connection settings the check was requested for
	RequestedAt time.Time
	FinishedAt  *time.Time
}

// NewConnectionCheck starts a check of the settings at generation.
func NewConnectionCheck(id string, generation int64, now time.Time) ConnectionCheck {
	return ConnectionCheck{ID: id, State: CheckPending, Generation: generation, RequestedAt: now.UTC()}
}

// Waiting reports a check that is still expected to finish.
func (c ConnectionCheck) Waiting(now time.Time) bool {
	return c.State == CheckPending && now.Sub(c.RequestedAt) < ConnectionCheckTimeout
}

// At is the check as it is shown at now: one that nobody finished in time is failed, not running forever.
func (c ConnectionCheck) At(now time.Time) ConnectionCheck {
	if c.State == CheckPending && !c.Waiting(now) {
		at := c.RequestedAt.Add(ConnectionCheckTimeout)
		c.State, c.Reason, c.FinishedAt = CheckFailed, CheckReasonExpired, &at
	}
	return c
}

var checkBotUsernameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// Succeed records that getMe answered as botUsername; false if the check is already finished. The name comes from
// the network: one that does not look like a Telegram username is dropped.
func (c *ConnectionCheck) Succeed(botUsername string, now time.Time) bool {
	if c.State != CheckPending {
		return false
	}
	u := strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if !checkBotUsernameRe.MatchString(u) {
		u = ""
	}
	at := now.UTC()
	c.State, c.Reason, c.BotUsername, c.FinishedAt = CheckOK, "", u, &at
	return true
}

// Fail records why the check failed; false if it is already finished. Anything but a known reason is
// CheckReasonUnknown.
func (c *ConnectionCheck) Fail(reason CheckReason, now time.Time) bool {
	if c.State != CheckPending {
		return false
	}
	if !slices.Contains(CheckReasons, reason) {
		reason = CheckReasonUnknown
	}
	at := now.UTC()
	c.State, c.Reason, c.BotUsername, c.FinishedAt = CheckFailed, reason, "", &at
	return true
}
