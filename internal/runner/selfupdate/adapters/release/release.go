// Package release downloads files of a GitHub release over HTTPS only (KIN-232): the base URL is fixed by the
// caller (domain.ReleaseBase in production), redirects may only lead to https:// URLs on the base host or GitHub's
// release asset hosts (KIN-259), and every download is bounded in size and time. The system proxy settings (HTTPS_PROXY, NO_PROXY) apply.
package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// Errors of a download.
var (
	ErrInsecure = errors.New("release downloads use https only")
	ErrTooLarge = errors.New("release file is larger than allowed")
	ErrStatus   = errors.New("release file not available")
	// ErrRedirectHost: a redirect left the base host and GitHub's release asset hosts.
	ErrRedirectHost = errors.New("release download redirected to a host that is not allowed")
)

// assetHosts are the hosts GitHub redirects release downloads to (release-assets.githubusercontent.com since 2025,
// objects.githubusercontent.com before). Nothing else is followed, not even another *.githubusercontent.com.
var assetHosts = []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"}

// allowedRedirect reports whether a redirect to host (host[:port]) may be followed from a client of baseHost: the
// base host on its own port, or an asset host on the default https port.
func allowedRedirect(baseHost, host string) bool {
	split := func(h string) (string, string) {
		port := ""
		if n, p, err := net.SplitHostPort(h); err == nil {
			h, port = n, p
		}
		if port == "443" {
			port = ""
		}
		return strings.ToLower(strings.TrimSuffix(h, ".")), port
	}
	h, port := split(host)
	if h == "" {
		return false
	}
	if bh, bport := split(baseHost); h == bh {
		return port == bport
	}
	return port == "" && slices.Contains(assetHosts, h)
}

// Client downloads release files from Base.
type Client struct {
	Base string
	HTTP *http.Client
}

// Timeout bounds one download (the archive is at most domain.MaxArchive).
const Timeout = 10 * time.Minute

// New returns a client for base (https:// only) with the proxy from the environment. transport nil: a default
// transport; tests pass the one of an httptest TLS server.
func New(base string, transport *http.Transport) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%w: %q", ErrInsecure, base)
	}
	if transport == nil {
		transport = &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: time.Minute,
			MaxIdleConns:          2,
			IdleConnTimeout:       30 * time.Second,
		}
	}
	transport.Proxy = http.ProxyFromEnvironment
	return &Client{Base: base, HTTP: &http.Client{Transport: transport, Timeout: Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("%w: redirect to %s", ErrInsecure, req.URL.Scheme)
			}
			if !allowedRedirect(u.Host, req.URL.Host) {
				return fmt.Errorf("%w: %s", ErrRedirectHost, req.URL.Hostname())
			}
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return nil
		}}}, nil
}

// Download writes file name of release v to w, at most max bytes.
func (c *Client) Download(ctx context.Context, v protocol.Version, name string, max int64, w io.Writer) error {
	u := domain.ReleaseFileURL(c.Base, v, name)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "kindevai-runner-self-update")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s of v%s: HTTP %d", ErrStatus, name, v, resp.StatusCode)
	}
	if resp.ContentLength > max {
		return fmt.Errorf("%w: %s", ErrTooLarge, name)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, max+1))
	if err != nil {
		return fmt.Errorf("downloading %s: %w", name, err)
	}
	if n > max {
		return fmt.Errorf("%w: %s", ErrTooLarge, name)
	}
	return nil
}
