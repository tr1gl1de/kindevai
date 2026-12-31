package tgtransport_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/nettest"
	"github.com/tr1gl1de/kindevai/internal/platform/tgtransport"
)

// httpProxy is a fake HTTP proxy: it records what reached it and answers a proxied request itself.
type httpProxy struct {
	*httptest.Server
	mu       sync.Mutex
	auth     []string // Proxy-Authorization of each request
	targets  []string // request URI as the proxy got it (absolute for a proxied plain request)
	connects atomic.Int64
}

// newHTTPProxy starts a proxy answering CONNECT with connectStatus and a plain proxied request with plainStatus.
func newHTTPProxy(t *testing.T, tlsProxy bool, connectStatus, plainStatus int) *httpProxy {
	t.Helper()
	p := &httpProxy{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.auth = append(p.auth, r.Header.Get("Proxy-Authorization"))
		p.targets = append(p.targets, r.RequestURI)
		p.mu.Unlock()
		if r.Method == http.MethodConnect {
			p.connects.Add(1)
			w.WriteHeader(connectStatus)
			return
		}
		w.WriteHeader(plainStatus)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"kindev_bot"}}`)
	})
	if tlsProxy {
		p.Server = httptest.NewTLSServer(h)
	} else {
		p.Server = httptest.NewServer(h)
	}
	t.Cleanup(p.Close)
	return p
}

func (p *httpProxy) seen() (auth, targets []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.auth...), append([]string(nil), p.targets...)
}

func (p *httpProxy) addr() string { return p.Listener.Addr().String() }

var wantBasic = "Basic " + base64.StdEncoding.EncodeToString([]byte(proxyUser+":"+proxyPassword))

func TestDirectWithoutProxy(t *testing.T) {
	t.Parallel()
	api := newAPI(t)
	for name, o := range map[string]tgtransport.Options{
		"no source":    {},
		"fixed source": {Source: tgtransport.Fixed(nil)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			before := api.hits.Load()
			resp, err := get(t, newProvider(t, o), api.getMe())
			mustOK(t, resp, err)
			if api.hits.Load() == before {
				t.Fatal("the request did not reach the API server")
			}
		})
	}
}

func TestHTTPProxyGetsTheRequestWithProxyAuthorization(t *testing.T) {
	t.Parallel()
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			t.Parallel()
			api := newAPI(t)
			px := newHTTPProxy(t, scheme == "https", http.StatusOK, http.StatusOK)
			o := tgtransport.Options{Source: tgtransport.Fixed(proxyAt(t, scheme, px.addr()))}
			if scheme == "https" {
				pool := x509.NewCertPool()
				pool.AddCert(px.Certificate())
				o.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
			}
			resp, err := get(t, newProvider(t, o), api.getMe())
			mustOK(t, resp, err)
			auth, targets := px.seen()
			if len(auth) != 1 || auth[0] != wantBasic {
				t.Fatalf("Proxy-Authorization = %q, want one %q", auth, wantBasic)
			}
			if !strings.HasPrefix(targets[0], api.URL+"/bot") {
				t.Fatalf("the proxy got %q, want the absolute API URL", targets[0])
			}
			if n := api.hits.Load(); n != 0 {
				t.Fatalf("%d requests went to the API directly", n)
			}
		})
	}
}

func TestSOCKS5ProxyGetsLoginAndPassword(t *testing.T) {
	t.Parallel()
	api := newAPI(t)
	socks := newSOCKS(t)
	p := newProvider(t, tgtransport.Options{Source: tgtransport.Fixed(proxyAt(t, "socks5", socks.ln.Addr().String()))})
	resp, err := get(t, p, api.getMe())
	mustOK(t, resp, err)
	creds, dests := socks.seen()
	if len(creds) != 1 || creds[0] != proxyUser+":"+proxyPassword {
		t.Fatalf("SOCKS5 credentials = %q", creds)
	}
	if len(dests) != 1 || dests[0] != api.Listener.Addr().String() {
		t.Fatalf("SOCKS5 CONNECT targets = %q, want %q", dests, api.Listener.Addr())
	}
	if api.hits.Load() != 1 {
		t.Fatalf("API hits = %d, want 1 (through the proxy)", api.hits.Load())
	}
}

// failure is one way a Bot API call fails, with the reason code the Owner is shown.
type failure struct {
	name string
	want tgtransport.Code
	// run makes the failing call and returns its error.
	run func(t *testing.T, o tgtransport.Options) error
}

func failures() []failure {
	return []failure{
		{"http proxy unreachable", tgtransport.CodeProxyUnreachable, func(t *testing.T, o tgtransport.Options) error {
			o.Source = tgtransport.Fixed(proxyAt(t, "http", nettest.HoldAddr(t)))
			_, err := get(t, newProvider(t, o), newAPI(t).getMe())
			return err
		}},
		{"socks5 proxy unreachable", tgtransport.CodeProxyUnreachable, func(t *testing.T, o tgtransport.Options) error {
			o.Source = tgtransport.Fixed(proxyAt(t, "socks5", nettest.HoldAddr(t)))
			_, err := get(t, newProvider(t, o), newAPI(t).getMe())
			return err
		}},
		{"proxy refuses to connect", tgtransport.CodeProxyUnreachable, func(t *testing.T, o tgtransport.Options) error {
			px := newHTTPProxy(t, false, http.StatusBadGateway, http.StatusOK)
			o.Source = tgtransport.Fixed(proxyAt(t, "http", px.addr()))
			_, err := get(t, newProvider(t, o), "https://api.telegram.invalid/bot"+botToken+"/getMe")
			return err
		}},
		{"407 on CONNECT", tgtransport.CodeProxyAuthFailed, func(t *testing.T, o tgtransport.Options) error {
			px := newHTTPProxy(t, false, http.StatusProxyAuthRequired, http.StatusOK)
			o.Source = tgtransport.Fixed(proxyAt(t, "http", px.addr()))
			_, err := get(t, newProvider(t, o), "https://api.telegram.invalid/bot"+botToken+"/getMe")
			if px.connects.Load() == 0 {
				t.Error("the proxy saw no CONNECT")
			}
			return err
		}},
		{"407 on a plain request", tgtransport.CodeProxyAuthFailed, func(t *testing.T, o tgtransport.Options) error {
			px := newHTTPProxy(t, false, http.StatusOK, http.StatusProxyAuthRequired)
			o.Source = tgtransport.Fixed(proxyAt(t, "http", px.addr()))
			resp, err := get(t, newProvider(t, o), newAPI(t).getMe())
			if resp != nil {
				t.Error("a 407 answer was returned as a response")
			}
			return err
		}},
		{"socks5 wrong password", tgtransport.CodeProxyAuthFailed, func(t *testing.T, o tgtransport.Options) error {
			px := proxyAt(t, "socks5", newSOCKS(t).ln.Addr().String())
			px.Password += "-wrong"
			o.Source = tgtransport.Fixed(px)
			_, err := get(t, newProvider(t, o), newAPI(t).getMe())
			return err
		}},
		{"socks5 credentials missing", tgtransport.CodeProxyAuthFailed, func(t *testing.T, o tgtransport.Options) error {
			px := proxyAt(t, "socks5", newSOCKS(t).ln.Addr().String())
			px.Username, px.Password = "", ""
			o.Source = tgtransport.Fixed(px)
			_, err := get(t, newProvider(t, o), newAPI(t).getMe())
			return err
		}},
		{"timeout", tgtransport.CodeTimeout, func(t *testing.T, o tgtransport.Options) error {
			release := make(chan struct{})
			slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))
			t.Cleanup(slow.Close)
			t.Cleanup(func() { close(release) })
			c, err := newProvider(t, o).Client(t.Context(), 50*time.Millisecond)
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, slow.URL+"/bot"+botToken+"/getUpdates", nil)
			resp, err := c.Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("errors.Is(err, context.DeadlineExceeded) = false for %v", err)
			}
			return err
		}},
		{"API unreachable", tgtransport.CodeNetwork, func(t *testing.T, o tgtransport.Options) error {
			_, err := get(t, newProvider(t, o), "http://"+nettest.HoldAddr(t)+"/bot"+botToken+"/getMe")
			return err
		}},
		{"409 from another consumer", tgtransport.CodeConflict, func(*testing.T, tgtransport.Options) error {
			return tgtransport.APIError(http.StatusConflict,
				"Conflict: terminated by other getUpdates request; make sure that only one bot instance is running")
		}},
		{"401 for the token", tgtransport.CodeBotTokenRejected, func(*testing.T, tgtransport.Options) error {
			return tgtransport.APIError(http.StatusUnauthorized, "Unauthorized")
		}},
		{"404 for a malformed token", tgtransport.CodeBotTokenRejected, func(*testing.T, tgtransport.Options) error {
			return tgtransport.APIError(http.StatusNotFound, "Not Found")
		}},
		{"another API error", tgtransport.CodeAPI, func(*testing.T, tgtransport.Options) error {
			return tgtransport.APIError(http.StatusBadRequest, "Bad Request: chat not found; token "+botToken+
				" via socks5://"+proxyUser+":"+proxyPassword+"@10.0.0.1:1080")
		}},
	}
}

func TestErrorsAreClassifiedAndLeakNoSecret(t *testing.T) {
	t.Parallel()
	for _, f := range failures() {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			logger, logs := newLogger()
			err := f.run(t, tgtransport.Options{Logger: logger})
			if err == nil {
				t.Fatal("the call succeeded")
			}
			if got := tgtransport.CodeOf(err); got != f.want {
				t.Fatalf("code = %q, want %q (error: %v)", got, f.want, err)
			}
			var te *tgtransport.Error
			if !errors.As(err, &te) {
				t.Fatalf("error is %T, want *tgtransport.Error", err)
			}
			// What a caller does with the error: wraps it, prints it, logs it.
			logger.Warn("polling Telegram", "err", err, "wrapped", fmt.Errorf("getMe: %w", err), "code", te.Code)
			texts := map[string]string{
				"Error()": err.Error(),
				"%+v":     fmt.Sprintf("%+v", err),
				"%#v":     fmt.Sprintf("%#v", err),
				"log":     logs.String(),
			}
			for where, text := range texts {
				for what, secret := range map[string]string{"bot token": botToken, "proxy password": proxyPassword,
					"proxy login": proxyUser, "token secret part": botToken[10:]} {
					if strings.Contains(text, secret) {
						t.Errorf("the %s leaked into %s: %s", what, where, text)
					}
				}
			}
			if !strings.Contains(logs.String(), string(f.want)) {
				t.Errorf("the log does not name the reason %q: %s", f.want, logs)
			}
		})
	}
}

func TestProxyIsPrintedWithoutCredentials(t *testing.T) {
	t.Parallel()
	logger, logs := newLogger()
	px := tgtransport.Proxy{Scheme: "socks5", Host: "proxy.example.org", Port: 1080, Username: proxyUser, Password: proxyPassword}
	if got := px.String(); got != "socks5://proxy.example.org:1080" {
		t.Fatalf("String() = %q", got)
	}
	if got := (tgtransport.Proxy{Scheme: "http", Host: "2001:db8::1", Port: 3128}).String(); got != "http://[2001:db8::1]:3128" {
		t.Fatalf("String() of an IPv6 host = %q", got)
	}
	s := tgtransport.Settings{Generation: "7", Proxy: &px}
	c, err := newProvider(t, tgtransport.Options{Source: tgtransport.Fixed(&px)}).Client(t.Context(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("settings", "proxy", px, "pointer", &px, "settings", s, "client", c)
	out := logs.String() + fmt.Sprintf("|%v|%+v|%#v|%s|%v|%+v|%#v|%v|%+v|%#v", px, px, px, &px, s, s, s, c, c, c)
	for _, secret := range []string{proxyUser, proxyPassword} {
		if strings.Contains(out, secret) {
			t.Fatalf("credentials leaked: %s", out)
		}
	}
	if !strings.Contains(out, "proxy.example.org:1080") {
		t.Fatalf("the proxy address is missing: %s", out)
	}
}

// liveSource is a Source whose settings a test changes while the provider is in use.
type liveSource struct {
	mu    sync.Mutex
	s     tgtransport.Settings
	err   error
	loads int
}

func (l *liveSource) Generation(context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.s.Generation, l.err
}

func (l *liveSource) Load(context.Context) (tgtransport.Settings, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loads++
	return l.s, l.err
}

func (l *liveSource) set(gen string, p *tgtransport.Proxy) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.s = tgtransport.Settings{Generation: gen, Proxy: p}
}

func (l *liveSource) loaded() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loads
}

func TestNewGenerationChangesTheTransportOfTheNextRequest(t *testing.T) {
	t.Parallel()
	// Read only: the process-wide transport must stay as it was.
	def := http.DefaultTransport.(*http.Transport) //nolint:forbidigo // compared, never used for a request
	proxyFn, dialFn := reflect.ValueOf(def.Proxy).Pointer(), reflect.ValueOf(def.DialContext).Pointer()

	api := newAPI(t)
	px := newHTTPProxy(t, false, http.StatusOK, http.StatusOK)
	socks := newSOCKS(t)
	logger, logs := newLogger()
	src := &liveSource{}
	src.set("1", nil)
	p := newProvider(t, tgtransport.Options{Source: src, Logger: logger})

	hits := func() (direct int64, viaHTTP, viaSOCKS int) {
		auth, _ := px.seen()
		creds, _ := socks.seen()
		return api.hits.Load(), len(auth), len(creds)
	}
	step := func(name string, wantDirect int64, wantHTTP, wantSOCKS int) {
		t.Helper()
		for range 2 { // the second request of a generation reuses its transport
			resp, err := get(t, p, api.getMe())
			mustOK(t, resp, err)
			_ = resp.Body.Close()
		}
		if d, h, s := hits(); d != wantDirect || h != wantHTTP || s != wantSOCKS {
			t.Fatalf("%s: direct=%d http=%d socks=%d, want %d %d %d", name, d, h, s, wantDirect, wantHTTP, wantSOCKS)
		}
	}
	step("no proxy", 2, 0, 0)
	src.set("2", proxyAt(t, "http", px.addr()))
	step("http proxy", 2, 2, 0)
	src.set("3", proxyAt(t, "socks5", socks.ln.Addr().String()))
	step("socks5 proxy", 4, 2, 1) // the API is reached through SOCKS5 over one kept-alive tunnel
	src.set("4", nil)
	step("proxy cleared", 6, 2, 1)

	if n := src.loaded(); n != 4 {
		t.Fatalf("settings were loaded %d times, want once per generation (4)", n)
	}
	if reflect.ValueOf(def.Proxy).Pointer() != proxyFn || reflect.ValueOf(def.DialContext).Pointer() != dialFn {
		t.Fatal("http.DefaultTransport was changed")
	}
	for _, secret := range []string{proxyUser, proxyPassword, botToken} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("a secret leaked into the log: %s", logs)
		}
	}
	if !strings.Contains(logs.String(), "socks5://"+socks.ln.Addr().String()) {
		t.Fatalf("the log does not name the new proxy: %s", logs)
	}
}

func TestSettingsFailureNeverFallsBackToADirectCall(t *testing.T) {
	t.Parallel()
	api := newAPI(t)
	src := &liveSource{}
	src.set("1", proxyAt(t, "http", nettest.HoldAddr(t)))
	p := newProvider(t, tgtransport.Options{Source: src})
	if _, err := get(t, p, api.getMe()); tgtransport.CodeOf(err) != tgtransport.CodeProxyUnreachable {
		t.Fatalf("err = %v, want proxy_unreachable", err)
	}

	cases := map[string]func(){
		"settings cannot be read": func() {
			src.mu.Lock()
			src.s.Generation, src.err = "2", errors.New("vault: sealed "+proxyPassword)
			src.mu.Unlock()
		},
		"unknown scheme": func() {
			src.mu.Lock()
			src.err = nil
			src.mu.Unlock()
			src.set("3", &tgtransport.Proxy{Scheme: "ftp", Host: "127.0.0.1", Port: 21, Password: proxyPassword})
		},
		"no host":  func() { src.set("4", &tgtransport.Proxy{Scheme: "http", Port: 8080}) },
		"bad port": func() { src.set("5", &tgtransport.Proxy{Scheme: "socks5", Host: "127.0.0.1", Port: 70000}) },
	}
	for _, name := range []string{"settings cannot be read", "unknown scheme", "no host", "bad port"} {
		cases[name]()
		c, err := p.Client(t.Context(), 0)
		if err == nil || c != nil {
			t.Fatalf("%s: Client() = %v, %v; want an error", name, c, err)
		}
		if strings.Contains(err.Error(), proxyPassword) {
			t.Fatalf("%s: the password leaked: %v", name, err)
		}
	}
	if n := api.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the API without the proxy", n)
	}
}

func TestCancelledRequestReturnsTheContextError(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })
	c, err := newProvider(t, tgtransport.Options{}).Client(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-started
		cancel()
	}()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, slow.URL+"/bot"+botToken+"/getUpdates", nil)
	resp, err := c.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), botToken) {
		t.Fatalf("the token leaked: %v", err)
	}
}

func TestCodeOf(t *testing.T) {
	t.Parallel()
	if got := tgtransport.CodeOf(nil); got != "" {
		t.Fatalf("CodeOf(nil) = %q", got)
	}
	if got := tgtransport.CodeOf(errors.New("x")); got != tgtransport.CodeUnknown {
		t.Fatalf("CodeOf(plain) = %q", got)
	}
	wrapped := fmt.Errorf("probing: %w", tgtransport.APIError(http.StatusConflict, "Conflict"))
	if got := tgtransport.CodeOf(wrapped); got != tgtransport.CodeConflict {
		t.Fatalf("CodeOf(wrapped 409) = %q", got)
	}
}
