// Package tgtransport gives the Telegram adapters the HTTP client of their Bot API calls. The client follows the
// proxy settings the Owner saves in the panel: a Provider compares the settings' generation before every call and
// rebuilds its transport when it changed, so a running poller and sender switch without a restart. The proxy
// (HTTP, HTTPS or SOCKS5, with a login and a password) belongs to this client alone; http.DefaultTransport and the
// platform's other outbound calls are untouched.
//
// Failures are classified into reason codes (Code) and returned as *Error, whose text never holds the bot token or
// the proxy credentials. When the settings cannot be read or are invalid no client is given at all: a configured
// proxy is never silently replaced by a direct connection.
package tgtransport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

// Proxy schemes.
const (
	SchemeHTTP   = "http"
	SchemeHTTPS  = "https"
	SchemeSOCKS5 = "socks5"
)

// Proxy is the proxy of the Bot API calls. Printing, logging or marshalling it shows the address only.
type Proxy struct {
	Scheme   string // SchemeHTTP, SchemeHTTPS or SchemeSOCKS5
	Host     string
	Port     int
	Username string
	Password string
}

// String is the proxy address without the credentials.
func (p Proxy) String() string {
	return p.Scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
}

// GoString keeps the credentials out of %#v.
func (p Proxy) GoString() string { return "tgtransport.Proxy(" + p.String() + ")" }

// LogValue keeps the credentials out of slog.
func (p Proxy) LogValue() slog.Value { return slog.StringValue(p.String()) }

// MarshalJSON keeps the credentials out of JSON (a logged struct that holds a Proxy).
func (p Proxy) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(p.String())), nil }

func (p Proxy) hasCredentials() bool { return p.Username != "" || p.Password != "" }

func (p Proxy) validate() error {
	switch p.Scheme {
	case SchemeHTTP, SchemeHTTPS, SchemeSOCKS5:
	default:
		return errors.New("unsupported proxy scheme")
	}
	if p.Host == "" || strings.ContainsAny(p.Host, "/@?# ") {
		return errors.New("invalid proxy host")
	}
	if p.Port < 1 || p.Port > 65535 {
		return errors.New("invalid proxy port")
	}
	return nil
}

// Settings are the transport settings of one generation.
type Settings struct {
	// Generation changes with every saved change of the settings; values are only compared for equality.
	Generation string
	Proxy      *Proxy // nil: connect directly, as before the proxy setting existed
}

// Source reads the saved settings. Generation is called before every Bot API call and must be cheap (no secret
// is decrypted for it); Load is called once per generation.
type Source interface {
	Generation(ctx context.Context) (string, error)
	Load(ctx context.Context) (Settings, error)
}

type fixed struct{ p *Proxy }

func (fixed) Generation(context.Context) (string, error) { return "fixed", nil }
func (f fixed) Load(context.Context) (Settings, error) {
	return Settings{Generation: "fixed", Proxy: f.p}, nil
}

// Fixed is a Source of settings that never change; nil connects directly.
func Fixed(p *Proxy) Source { return fixed{p: p} }

// Options configure a Provider.
type Options struct {
	Source Source       // nil: always direct
	Logger *slog.Logger // optional; a change of the transport is logged without credentials
	// TLSClientConfig replaces the transport's TLS settings (tests trust their own proxy or API certificate).
	TLSClientConfig *tls.Config
}

// Provider hands out the client of the current settings. It is safe for concurrent use.
type Provider struct {
	src    Source
	logger *slog.Logger
	tls    *tls.Config

	mu  sync.Mutex
	cur *state // nil until the first call
}

// state is the transport of one generation.
type state struct {
	gen     string
	rt      *http.Transport
	secrets []string // the proxy credentials, to scrub from error details
}

// New returns a provider; the transport is built on the first call of Client.
func New(o Options) *Provider {
	if o.Source == nil {
		o.Source = Fixed(nil)
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return &Provider{src: o.Source, logger: o.Logger, tls: o.TLSClientConfig}
}

// Close drops the idle connections of the current transport.
func (p *Provider) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil {
		p.cur.rt.CloseIdleConnections()
	}
}

// Client returns the client of the settings saved now; timeout bounds one call (0: no limit but the request's
// context). Take a client for every call: the one of an earlier generation keeps its old transport.
func (p *Provider) Client(ctx context.Context, timeout time.Duration) (*Client, error) {
	st, err := p.state(ctx)
	if err != nil {
		return nil, err
	}
	return &Client{hc: &http.Client{Transport: st.rt, Timeout: timeout}, st: st}, nil
}

func (p *Provider) state(ctx context.Context) (*state, error) {
	gen, err := p.src.Generation(ctx)
	if err != nil {
		return nil, errors.New("telegram transport: reading the settings generation failed")
	}
	p.mu.Lock()
	cur := p.cur
	p.mu.Unlock()
	if cur != nil && cur.gen == gen {
		return cur, nil
	}
	// Built outside the lock: Load may decrypt the credentials, and calls of the old generation go on meanwhile.
	s, err := p.src.Load(ctx)
	if err != nil {
		return nil, errors.New("telegram transport: reading the settings failed")
	}
	st, err := p.build(s)
	if err != nil {
		return nil, fmt.Errorf("telegram transport: %w", err)
	}
	p.mu.Lock()
	old := p.cur
	p.cur = st
	p.mu.Unlock()
	if old != nil {
		old.rt.CloseIdleConnections() // calls in flight finish on the old transport; nothing new starts on it
	}
	if s.Proxy != nil {
		p.logger.Info("telegram transport configured", "proxy", s.Proxy.String(), "credentials", s.Proxy.hasCredentials())
	} else {
		p.logger.Info("telegram transport configured", "proxy", "none")
	}
	return st, nil
}

// build makes the transport of s: a copy of http.DefaultTransport (the same timeouts and pooling as the clients
// the adapters used before) with the proxy set for this copy only.
func (p *Provider) build(s Settings) (*state, error) {
	rt := http.DefaultTransport.(*http.Transport).Clone()
	if p.tls != nil {
		rt.TLSClientConfig = p.tls.Clone()
	}
	st := &state{gen: s.Generation, rt: rt}
	px := s.Proxy
	if px == nil {
		return st, nil // Proxy stays http.ProxyFromEnvironment, as it was for the adapters' own clients
	}
	if err := px.validate(); err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(px.Host, strconv.Itoa(px.Port))
	st.secrets = credentialForms(px.Username, px.Password)
	if px.Scheme == SchemeSOCKS5 {
		var auth *proxy.Auth
		if px.hasCredentials() {
			auth = &proxy.Auth{User: px.Username, Password: px.Password}
		}
		d, err := proxy.SOCKS5("tcp", addr, auth, proxyDialer{&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}})
		if err != nil {
			return nil, errors.New("building the SOCKS5 dialer failed")
		}
		cd, ok := d.(proxy.ContextDialer)
		if !ok {
			return nil, errors.New("the SOCKS5 dialer does not take a context")
		}
		rt.Proxy = nil // not the environment's proxy on top of this one
		rt.DialContext = cd.DialContext
		return st, nil
	}
	u := &url.URL{Scheme: px.Scheme, Host: addr}
	if px.hasCredentials() {
		u.User = url.UserPassword(px.Username, px.Password)
	}
	rt.Proxy = http.ProxyURL(u)
	// Without the hook a refused CONNECT is an error known only by its text.
	rt.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
		if res.StatusCode != http.StatusOK {
			return &proxyStatusError{status: res.StatusCode}
		}
		return nil
	}
	return st, nil
}

// credentialForms lists the spellings of the credentials an error text could hold. A login shorter than four
// characters is left out: masking it would garble ordinary words, and no error of the transports prints it.
func credentialForms(user, password string) []string {
	var out []string
	add := func(v string) {
		if v != "" {
			out = append(out, v, url.QueryEscape(v), url.PathEscape(v), url.User(v).String())
		}
	}
	add(password)
	if len(user) >= 4 {
		add(user)
	}
	return out
}

// proxyDialer connects to the SOCKS5 proxy and marks a failure to do so.
type proxyDialer struct{ d *net.Dialer }

func (f proxyDialer) Dial(network, addr string) (net.Conn, error) {
	return f.DialContext(context.Background(), network, addr)
}

func (f proxyDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	c, err := f.d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, &proxyDialError{err: err}
	}
	return c, nil
}

// Client performs Bot API calls over the transport of one settings generation.
type Client struct {
	hc *http.Client
	st *state // behind a pointer: printing a Client must not print the credentials
}

// Do sends req. A failure is the request context's error when the caller cancelled it, otherwise an *Error; neither
// holds the request URL (and so the bot token). A 407 answer of the proxy is returned as an *Error too. Other
// answers are returned as they are: classify a Bot API answer that is not ok with APIError.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.hc.Do(req) //nolint:gosec // G704: the adapters build the URL from the fixed Bot API base
	if err != nil {
		if ctxErr := req.Context().Err(); errors.Is(ctxErr, context.Canceled) {
			return nil, ctxErr
		}
		return nil, classify(err, append(tokenOf(req.URL), c.st.secrets...))
	}
	if resp.StatusCode == http.StatusProxyAuthRequired { // Telegram never answers 407: it is the proxy's
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return nil, &Error{Code: CodeProxyAuthFailed, Status: resp.StatusCode}
	}
	return resp, nil
}

// tokenOf is the bot token inside a Bot API URL (/bot<token>/method, /file/bot<token>/path), if any.
func tokenOf(u *url.URL) []string {
	if u == nil {
		return nil
	}
	for seg := range strings.SplitSeq(u.Path, "/") {
		if t, ok := strings.CutPrefix(seg, "bot"); ok && t != "" {
			return []string{t, url.PathEscape(t), url.QueryEscape(t)}
		}
	}
	return nil
}
