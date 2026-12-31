// Package official downloads the SDKs from their official sources and nothing else: Go from go.dev (its files are
// served by dl.google.com), Node from nodejs.org. Every request goes over https to a host of the SDK's pinned list;
// a redirect anywhere else, another scheme or another host is refused before a byte is sent (code "source").
//
// Trust does not rest on the connection alone. An archive is accepted only with the SHA-256 the official index
// gives for exactly the file name the runner computed from the version and the platform (Go: the JSON index of
// go.dev/dl; Node: the release's SHASUMS256.txt). Node's SHASUMS256.txt must also carry a valid OpenPGP signature
// of one of the release keys pinned in keys/ (nodejs/release-keys, the list in Node's README; December 2026).
// Nothing an index answers is ever used as an address, a file name or a command.
package official

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// The official sources.
const (
	GoBase   = "https://go.dev/dl/"
	NodeBase = "https://nodejs.org/dist/"
)

const (
	maxIndex     = 32 << 20 // Go's index of every release is 2.3 MB, Node's 350 kB
	maxChecksums = 1 << 20
	maxSignature = 64 << 10
	maxRedirects = 3
	retries      = 2
	// idleTimeout ends a download that stopped sending.
	idleTimeout = time.Minute
)

// Client asks the official sources.
type Client struct {
	// GoBase and NodeBase are where Go's index and files and Node's releases are; Hosts the hosts each SDK's
	// requests and redirects may reach. Tests point them at their own servers.
	GoBase, NodeBase string
	Hosts            map[string][]string
	// Keys are the OpenPGP keys whose signature of Node's SHASUMS256.txt is accepted.
	Keys openpgp.EntityList
	HTTP *http.Client
	// Transport is what New made the requests go out with (nil after NewWith): its proxy is the network profile's.
	Transport *http.Transport
	// Pause is the time between the tries of a request that got no answer.
	Pause time.Duration

	mu      sync.Mutex
	goIndex []goRelease
}

// ForProfile is a client that reaches the official sources through the runner's default network profile. Only its
// proxy applies: the allowlist is for what an agent may reach, and the installer talks to its own pinned hosts. A
// strict profile without a proxy lets nothing out, so nothing is installed.
func ForProfile(p protocol.NetworkProfile) (*Client, error) {
	if p.Enforcement == "strict" && p.Proxy == nil {
		return nil, domain.Fail(domain.ErrNetworkProfile, "the strict network profile has no proxy")
	}
	return New(p.Proxy)
}

// New is a client of the official sources. proxy is the network profile's; nil: the process environment's
// (HTTPS_PROXY, NO_PROXY), if any.
func New(proxy *protocol.NetworkProxy) (*Client, error) {
	tr := &http.Transport{
		Proxy:                 proxyFunc(proxy),
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: time.Minute,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	c, err := NewWith(tr)
	if err != nil {
		return nil, err
	}
	c.Transport = tr
	return c, nil
}

// NewWith is a client of the official sources that sends its requests with tr.
func NewWith(tr http.RoundTripper) (*Client, error) {
	keys, err := ReleaseKeys()
	if err != nil {
		return nil, domain.Fail(domain.ErrInternal, "%w", err)
	}
	c := &Client{GoBase: GoBase, NodeBase: NodeBase, Hosts: map[string][]string{}, Keys: keys, Pause: 2 * time.Second}
	for _, sdk := range domain.SDKs() {
		spec, _ := domain.SpecOf(sdk)
		c.Hosts[sdk] = slices.Clone(spec.Hosts)
	}
	c.HTTP = &http.Client{Transport: pinned{c: c, next: tr}, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return domain.Fail(domain.ErrSource, "more than %d redirects", maxRedirects)
		}
		return nil
	}}
	return c, nil
}

// proxyFunc is a transport's Proxy for p.
func proxyFunc(p *protocol.NetworkProxy) func(*http.Request) (*url.URL, error) {
	if p == nil {
		return http.ProxyFromEnvironment
	}
	u := &url.URL{Scheme: p.Scheme, Host: net.JoinHostPort(p.Host, strconv.Itoa(p.Port))}
	switch {
	case p.Username != "" && p.Password != "":
		u.User = url.UserPassword(p.Username, p.Password)
	case p.Username != "":
		u.User = url.User(p.Username)
	}
	return http.ProxyURL(u)
}

type sdkKey struct{}

// pinned lets a request through only over https to a host of its SDK's list. Redirects pass here too.
type pinned struct {
	c    *Client
	next http.RoundTripper
}

func (p pinned) RoundTrip(req *http.Request) (*http.Response, error) {
	sdk, _ := req.Context().Value(sdkKey{}).(string)
	if req.URL.Scheme != "https" || req.URL.User != nil || !slices.Contains(p.c.Hosts[sdk], req.URL.Host) {
		return nil, domain.Fail(domain.ErrSource, "%s://%.100s is not an official source of %s", req.URL.Scheme, req.URL.Host, sdk)
	}
	return p.next.RoundTrip(req)
}

// Published lists the versions the SDK's official index offers for the platform.
func (c *Client) Published(ctx context.Context, sdk string, pf domain.Platform) ([]domain.Published, error) {
	spec, ok := domain.SpecOf(sdk)
	if !ok {
		return nil, domain.Fail(domain.ErrPlatform, "%q is not an SDK this runner installs", sdk)
	}
	if err := spec.Supports(pf); err != nil {
		return nil, err
	}
	if sdk == domain.SDKNode {
		return c.nodePublished(ctx, pf)
	}
	return c.goPublished(ctx, pf)
}

// Download writes the release's archive to w and returns its SHA-256 (hex) once it is the one the official index
// names (and, for Node, signs). What was written must not be used unless the error is nil. progress gets the
// percentage of the download.
func (c *Client) Download(ctx context.Context, rel domain.Release, w io.Writer, progress func(int)) (string, error) {
	spec, ok := domain.SpecOf(rel.SDK)
	if !ok {
		return "", domain.Fail(domain.ErrPlatform, "%q is not an SDK this runner installs", rel.SDK)
	}
	if _, err := spec.Release(rel.Platform, rel.Version); err != nil { // the range, once more
		return "", err
	}
	var want, from string
	var err error
	if rel.SDK == domain.SDKNode {
		from = c.NodeBase + rel.Tag() + "/" + rel.File()
		want, err = c.nodeChecksum(ctx, rel)
	} else {
		from = c.GoBase + rel.File()
		want, err = c.goChecksum(ctx, rel)
	}
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := c.get(ctx, rel.SDK, from)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	idle := time.AfterFunc(idleTimeout, func() { cancel(errors.New("the download stalled")) })
	defer idle.Stop()
	if resp.ContentLength > domain.MaxArchive {
		return "", domain.Fail(domain.ErrPackage, "%s is larger than expected", rel.File())
	}
	h := sha256.New()
	meter := &meter{total: resp.ContentLength, report: progress, alive: func() { idle.Reset(idleTimeout) }}
	body := &reader{r: io.LimitReader(resp.Body, domain.MaxArchive+1)}
	n, err := io.Copy(io.MultiWriter(w, h, meter), body)
	got := hex.EncodeToString(h.Sum(nil))
	switch {
	case body.err != nil:
		return "", domain.Fail(domain.ErrDownload, "downloading %s: %w", rel.File(), errors.Join(body.err, context.Cause(ctx)))
	case err != nil:
		return "", err // the store's: no space, …
	case n > domain.MaxArchive:
		return "", domain.Fail(domain.ErrPackage, "%s is larger than expected", rel.File())
	case subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1:
		return "", domain.Fail(domain.ErrVerification, "%s does not have the SHA-256 %s publishes", rel.File(), spec.Source)
	}
	return got, nil
}

var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// reader remembers a failure to read, to tell it from a failure to write.
type reader struct {
	r   io.Reader
	err error
}

func (r *reader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

type meter struct {
	n, total int64
	last     int
	report   func(int)
	alive    func()
}

func (m *meter) Write(b []byte) (int, error) {
	m.alive()
	m.n += int64(len(b))
	if m.total > 0 && m.report != nil {
		if p := int(min(100, m.n*100/m.total)); p != m.last {
			m.last = p
			m.report(p)
		}
	}
	return len(b), nil
}

// small reads a short answer of the SDK's source.
func (c *Client) small(ctx context.Context, sdk, from string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := c.get(ctx, sdk, from)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, domain.Fail(domain.ErrDownload, "reading %s: %w", name(from), err)
	}
	if int64(len(b)) > limit {
		return nil, domain.Fail(domain.ErrDownload, "%s is larger than expected", name(from))
	}
	return b, nil
}

// name is the last part of an address, for an error's text.
func name(from string) string {
	u, err := url.Parse(from)
	if err != nil {
		return "the answer"
	}
	return u.Host + u.Path
}

func (c *Client) get(ctx context.Context, sdk, from string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.WithValue(ctx, sdkKey{}, sdk), http.MethodGet, from, nil)
	if err != nil {
		return nil, domain.Fail(domain.ErrSource, "%w", err)
	}
	req.Header.Set("User-Agent", "kindevai-runner")
	resp, err := c.HTTP.Do(req)
	for i := 0; i < retries && err != nil && ctx.Err() == nil && netCode(err) == domain.ErrDownload; i++ { // a dropped connection
		select {
		case <-ctx.Done():
		case <-time.After(c.Pause):
		}
		resp, err = c.HTTP.Do(req)
	}
	if err != nil {
		return nil, domain.Fail(netCode(err), "asking %s: %w", name(from), redacted(err))
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, domain.Fail(domain.ErrDownload, "%s: HTTP %d", name(from), resp.StatusCode)
	}
	return resp, nil
}

// netCode tells a refused source and a failing proxy from a failing download.
func netCode(err error) string {
	if e, ok := errors.AsType[*domain.Error](err); ok {
		return e.Code
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && (op.Op == "proxyconnect" || op.Op == "socks connect") {
		return domain.ErrProxy
	}
	for _, s := range []string{"Proxy Authentication Required", "proxyconnect", "socks connect", "username/password authentication failed"} {
		if strings.Contains(err.Error(), s) {
			return domain.ErrProxy
		}
	}
	return domain.ErrDownload
}

// redacted drops the URL a *url.Error repeats.
func redacted(err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		return u.Err
	}
	return err
}
