package httpprobe

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
)

// The default diagnostic endpoint (the Control Plane's DefaultDiagnosticURL) answers over both families; these names of
// the same service answer over one, which is the only way to choose the family behind a proxy.
const (
	defaultDiagnostic = "https://api64.ipify.org"
	diagnosticIPv4    = "https://api.ipify.org"
	diagnosticIPv6    = "https://api6.ipify.org"
)

// Measure determines the public addresses traffic leaves from on way out w (KIN-289): IPv4 and IPv6 apart, because a
// VPN that carries only IPv4 leaves IPv6 open and a CLI prefers it. The answer names codes, never error texts.
func (p *Prober) Measure(ctx context.Context, w egress.Exit) protocol.EgressRoute {
	r := protocol.EgressRoute{CLIs: w.CLIs}
	diag := w.Diagnostic
	if diag == "" {
		diag = defaultDiagnostic
	}
	proxy := w.Proxy
	if w.Upstream != nil {
		proxy = proxyURL(w.Upstream)
	}
	if proxy != nil {
		p.measureProxied(ctx, proxy, diag, &r)
		return r
	}
	ip, code := p.get(ctx, "tcp4", nil, diag)
	r.Code = code
	if code == "" {
		if ip.Is4() {
			r.IPv4 = ip.String()
		} else {
			r.Code = CodeDiagnosticInvalid
		}
	}
	if !p.ipv6() {
		return r
	}
	if ip, code := p.get(ctx, "tcp6", nil, diag); code == "" && ip.Is6() {
		r.IPv6 = ip.String()
		return r
	}
	// The address could not be read over IPv6. It matters only if the CLI's provider can be reached that way.
	for _, host := range w.Hosts {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		c, err := p.dialer()(dctx, "tcp6", net.JoinHostPort(host, "443"))
		cancel()
		if err == nil {
			_ = c.Close()
			r.IPv6Open = true
			return r
		}
	}
	return r
}

// measureProxied asks through the proxy: the proxy chooses the family, so the default service is asked once per family
// and an Owner's own endpoint once.
func (p *Prober) measureProxied(ctx context.Context, proxy *url.URL, diag string, r *protocol.EgressRoute) {
	if diag != defaultDiagnostic {
		ip, code := p.get(ctx, "", proxy, diag)
		switch r.Code = code; {
		case code != "":
		case ip.Is4():
			r.IPv4 = ip.String()
		default:
			r.IPv6 = ip.String()
		}
		return
	}
	ip, code := p.get(ctx, "", proxy, diagnosticIPv4)
	if r.Code = code; code == "" && ip.Is4() {
		r.IPv4 = ip.String()
	}
	if ip, code := p.get(ctx, "", proxy, diagnosticIPv6); code == "" && ip.Is6() {
		r.IPv6 = ip.String()
	}
}

func (p *Prober) dialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	if p.dial != nil {
		return p.dial
	}
	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext
}

// get reads the caller's address from diag; family "tcp4" or "tcp6" forces the family of a direct connection.
func (p *Prober) get(ctx context.Context, family string, proxy *url.URL, diag string) (netip.Addr, string) {
	tr := &http.Transport{
		Proxy: func(*http.Request) (*url.URL, error) { return proxy, nil },
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if family != "" {
				network = family
			}
			return p.dialer()(ctx, network, addr)
		},
		TLSClientConfig:       &tls.Config{RootCAs: p.RootCAs, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: p.timeout(),
		DisableKeepAlives:     true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: p.timeout(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ip, code, _ := p.observe(ctx, client, diag, func() bool { return false })
	return ip, code
}

// ipv6 reports whether the system has a route to the IPv6 internet (no packet is sent).
func (p *Prober) ipv6() bool {
	if p.hasIPv6 != nil {
		return p.hasIPv6()
	}
	return egress.SourceAddress("udp6", "[2001:4860:4860::8888]:443") != ""
}
