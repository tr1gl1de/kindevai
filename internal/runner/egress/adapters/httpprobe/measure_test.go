package httpprobe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
)

// fakeNet is an internet with the diagnostic services: what each answers per "<network> <host>", and the provider.
type fakeNet struct {
	prober  *Prober
	answers map[string]string
	mu      sync.Mutex
	dialled []string
}

func newFakeNet(t *testing.T, answers map[string]string) *fakeNet {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		DNSNames: []string{"api64.ipify.org", "api.ipify.org", "api6.ipify.org", "ip.example"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeNet{answers: answers}
	servers := map[string]string{}
	for k, ip := range answers {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, ip) }))
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}} //nolint:gosec // a test server
		srv.StartTLS()
		t.Cleanup(srv.Close)
		servers[k] = srv.Listener.Addr().String()
	}
	reach := func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		f.mu.Lock()
		f.dialled = append(f.dialled, network+" "+host)
		f.mu.Unlock()
		real, ok := servers[network+" "+host]
		if !ok {
			return nil, errors.New("unreachable")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", real)
	}
	// The proxy reaches what the "proxy" network does.
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := reach(r.Context(), "proxy", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer func() { _ = up.Close() }()
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(up, brw.Reader) }()
		_, _ = io.Copy(c, up)
	}))
	t.Cleanup(px.Close)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	f.prober = &Prober{RootCAs: pool, RequestTimeout: 5 * time.Second, hasIPv6: func() bool { return true },
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if strings.HasPrefix(addr, "proxy.example:") {
				return (&net.Dialer{}).DialContext(ctx, "tcp", px.Listener.Addr().String())
			}
			return reach(ctx, network, addr)
		}}
	return f
}

func TestMeasureDirect(t *testing.T) {
	t.Parallel()
	const v4, v6, host = "203.0.113.7", "2001:db8::7", "api.anthropic.com"
	for name, c := range map[string]struct {
		answers map[string]string
		noIPv6  bool
		want    protocol.EgressRoute
	}{
		"both families":                   {map[string]string{"tcp4 api64.ipify.org": v4, "tcp6 api64.ipify.org": v6}, false, protocol.EgressRoute{IPv4: v4, IPv6: v6}},
		"no IPv6 route":                   {map[string]string{"tcp4 api64.ipify.org": v4, "tcp6 api64.ipify.org": v6}, true, protocol.EgressRoute{IPv4: v4}},
		"IPv6 route that leads nowhere":   {map[string]string{"tcp4 api64.ipify.org": v4}, false, protocol.EgressRoute{IPv4: v4}},
		"provider reachable over IPv6":    {map[string]string{"tcp4 api64.ipify.org": v4, "tcp6 " + host: ""}, false, protocol.EgressRoute{IPv4: v4, IPv6Open: true}},
		"IPv4 blocked":                    {map[string]string{"tcp6 api64.ipify.org": v6}, false, protocol.EgressRoute{IPv6: v6, Code: CodeDiagnosticFailed}},
		"endpoint answers something else": {map[string]string{"tcp4 api64.ipify.org": "<html>"}, false, protocol.EgressRoute{Code: CodeDiagnosticInvalid}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFakeNet(t, c.answers)
			if c.noIPv6 {
				f.prober.hasIPv6 = func() bool { return false }
			}
			got := f.prober.Measure(t.Context(), egress.Exit{Hosts: []string{host}})
			if got.IPv4 != c.want.IPv4 || got.IPv6 != c.want.IPv6 || got.IPv6Open != c.want.IPv6Open || got.Code != c.want.Code {
				t.Fatalf("route = %+v, want %+v", got, c.want)
			}
		})
	}
}

// Through a proxy the measurement never touches the direct way, and sees an IPv6 exit of the proxy.
func TestMeasureThroughAProxy(t *testing.T) {
	t.Parallel()
	f := newFakeNet(t, map[string]string{"proxy api.ipify.org": "198.51.100.1", "proxy api6.ipify.org": "2001:db8::1",
		"proxy ip.example": "198.51.100.1", "tcp4 api64.ipify.org": "203.0.113.7"})
	px := &url.URL{Scheme: "http", Host: "proxy.example:3128"}
	if got := f.prober.Measure(t.Context(), egress.Exit{Proxy: px}); got.IPv4 != "198.51.100.1" || got.IPv6 != "2001:db8::1" || got.Code != "" {
		t.Fatalf("default endpoint: %+v", got)
	}
	up := &protocol.NetworkProxy{Scheme: "http", Host: "proxy.example", Port: 3128}
	if got := f.prober.Measure(t.Context(), egress.Exit{Upstream: up, Diagnostic: "https://ip.example"}); got.IPv4 != "198.51.100.1" || got.Code != "" {
		t.Fatalf("own endpoint: %+v", got)
	}
	for _, d := range f.dialled {
		if !strings.HasPrefix(d, "proxy ") {
			t.Fatalf("a direct connection: %v", f.dialled)
		}
	}
}
