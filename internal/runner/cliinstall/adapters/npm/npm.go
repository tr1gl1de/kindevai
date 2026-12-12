// Package npm downloads an AI CLI's package from the npm registry (KIN-290). Trust does not rest on TLS alone: the
// registry signs "<name>@<version>:<sha512 of the tarball>" of every package with an ECDSA key that is pinned here
// (as `npm audit signatures` checks it), and the tarball must have that SHA-512. The host is fixed, redirects are
// refused and nothing the registry answers is used as an address.
package npm

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

// Registry is the official npm registry.
const Registry = "https://registry.npmjs.org"

// Keys are the registry's signing keys by id (https://registry.npmjs.org/-/npm/v1/keys, the same as in the Sigstore
// TUF root npm ships with; December 2026). After a rotation installs fail with "verification" until the runner is
// updated; an expired key is not listed.
func Keys() map[string]string {
	return map[string]string{
		"SHA256:DhQ8wR5APBvFHLF/+Tc+AYvPOdTpcIDqOhxsBHRwC7U": "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEY6Ya7W++7aUPzvMTrezH6Ycx3c+HOKYCcNGybJZSCJq/fd7Qa8uuAKtdIkUQtQiEKERhAmE5lMMJhP8OkDOa2g==",
	}
}

const maxMetadata = 4 << 20

// idleTimeout ends a download that stopped sending.
const idleTimeout = time.Minute

// Client asks the registry at Base.
type Client struct {
	Base string
	Keys map[string]string // key id → base64 SPKI
	HTTP *http.Client
	// Pause is the time between the tries of a request that got no answer.
	Pause time.Duration
}

const retries = 2

// New is a client of the official registry. proxy is the runner's network profile's; nil: the process environment's
// (HTTPS_PROXY, NO_PROXY), if any.
func New(proxy *protocol.NetworkProxy) *Client {
	return &Client{Base: Registry, Keys: Keys(), Pause: 2 * time.Second, HTTP: HTTPClient(&http.Transport{
		Proxy:                 ProxyFunc(proxy),
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: time.Minute,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	})}
}

// HTTPClient follows no redirect: the registry serves its files itself.
func HTTPClient(tr http.RoundTripper) *http.Client {
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// ProxyFunc is a transport's Proxy for p.
func ProxyFunc(p *protocol.NetworkProxy) func(*http.Request) (*url.URL, error) {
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

// Latest is the release the spec's tag names now, never older than its minimum.
func (c *Client) Latest(ctx context.Context, s domain.Spec) (protocol.Version, error) {
	var tags map[string]string
	if err := c.metadata(ctx, "/-/package/"+url.PathEscape(s.Main)+"/dist-tags", &tags); err != nil {
		return protocol.Version{}, err
	}
	v, ok := protocol.ParseVersion(tags[s.Tag])
	if !ok || v.Compare(s.Min) < 0 {
		return protocol.Version{}, domain.Fail(protocol.InstallErrPackage, "tag %s of %s is %.40q; expected a release from %s on", s.Tag, s.Main, tags[s.Tag], s.Min)
	}
	return v, nil
}

// Download checks the package's signature, then writes its tarball to w and checks that its SHA-512 is the signed
// one. What was written must not be used unless the error is nil. progress gets the percentage of the download.
func (c *Client) Download(ctx context.Context, p domain.Package, w io.Writer, progress func(int)) error {
	want, err := c.signedHash(ctx, p)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := c.get(ctx, "/"+p.Name+"/-/"+p.File())
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	idle := time.AfterFunc(idleTimeout, func() { cancel(errors.New("the download stalled")) })
	defer idle.Stop()
	if resp.ContentLength > domain.MaxArchive {
		return domain.Fail(protocol.InstallErrPackage, "%s is larger than expected", p.File())
	}
	h := sha512.New()
	meter := &meter{total: resp.ContentLength, report: progress, alive: func() { idle.Reset(idleTimeout) }}
	body := &reader{r: io.LimitReader(resp.Body, domain.MaxArchive+1)}
	n, err := io.Copy(io.MultiWriter(w, h, meter), body)
	switch {
	case body.err != nil:
		return domain.Fail(protocol.InstallErrDownload, "downloading %s: %w", p.File(), errors.Join(body.err, context.Cause(ctx)))
	case err != nil:
		return err // the store's: no space, …
	case n > domain.MaxArchive:
		return domain.Fail(protocol.InstallErrPackage, "%s is larger than expected", p.File())
	case subtle.ConstantTimeCompare(h.Sum(nil), want) != 1:
		return domain.Fail(protocol.InstallErrVerification, "%s does not have the signed SHA-512", p.File())
	}
	return nil
}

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

// signedHash is the SHA-512 of the package's tarball, as signed by one of the pinned keys for exactly this name and
// version.
func (c *Client) signedHash(ctx context.Context, p domain.Package) ([]byte, error) {
	var m struct {
		Dist struct {
			Integrity  string `json:"integrity"`
			Signatures []struct {
				KeyID string `json:"keyid"`
				Sig   string `json:"sig"`
			} `json:"signatures"`
		} `json:"dist"`
	}
	if err := c.metadata(ctx, "/"+p.Name+"/"+p.Version, &m); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(p.Name + "@" + p.Version + ":" + m.Dist.Integrity))
	signed := false
	for _, s := range m.Dist.Signatures {
		sig, err := base64.StdEncoding.DecodeString(s.Sig)
		if key := c.key(s.KeyID); key != nil && err == nil && ecdsa.VerifyASN1(key, sum[:], sig) {
			signed = true
			break
		}
	}
	if !signed {
		return nil, domain.Fail(protocol.InstallErrVerification, "%s@%s has no valid signature of a known registry key", p.Name, p.Version)
	}
	b64, ok := strings.CutPrefix(m.Dist.Integrity, "sha512-")
	want, err := base64.StdEncoding.DecodeString(b64)
	if !ok || err != nil || len(want) != sha512.Size {
		return nil, domain.Fail(protocol.InstallErrVerification, "%s@%s has no SHA-512", p.Name, p.Version)
	}
	return want, nil
}

func (c *Client) key(id string) *ecdsa.PublicKey {
	der, err := base64.StdEncoding.DecodeString(c.Keys[id])
	if err != nil || len(der) == 0 {
		return nil
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil
	}
	pub, _ := k.(*ecdsa.PublicKey)
	return pub
}

func (c *Client) metadata(ctx context.Context, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	resp, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadata+1))
	if err != nil {
		return domain.Fail(protocol.InstallErrDownload, "reading %s: %w", path, err)
	}
	if len(b) > maxMetadata || json.Unmarshal(b, into) != nil {
		return domain.Fail(protocol.InstallErrDownload, "%s: not the registry's answer", path)
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "kindevai-runner")
	resp, err := c.HTTP.Do(req)
	for i := 0; i < retries && err != nil && ctx.Err() == nil && netCode(err) == protocol.InstallErrDownload; i++ { // a dropped connection
		select {
		case <-ctx.Done():
		case <-time.After(c.Pause):
		}
		resp, err = c.HTTP.Do(req)
	}
	if err != nil {
		return nil, domain.Fail(netCode(err), "asking the npm registry: %w", redacted(err))
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, domain.Fail(protocol.InstallErrDownload, "npm registry: HTTP %d for %s", resp.StatusCode, path)
	}
	return resp, nil
}

// netCode tells a failing proxy from a failing registry.
func netCode(err error) string {
	if op, ok := errors.AsType[*net.OpError](err); ok && (op.Op == "proxyconnect" || op.Op == "socks connect") {
		return protocol.InstallErrProxy
	}
	for _, s := range []string{"Proxy Authentication Required", "proxyconnect", "socks connect", "username/password authentication failed"} {
		if strings.Contains(err.Error(), s) {
			return protocol.InstallErrProxy
		}
	}
	return protocol.InstallErrDownload
}

// redacted drops the URL a *url.Error repeats.
func redacted(err error) error {
	if u, ok := errors.AsType[*url.Error](err); ok {
		return u.Err
	}
	return err
}
