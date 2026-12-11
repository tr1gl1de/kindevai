package release

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func client(t *testing.T, h http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/releases/download/", srv.Client().Transport.(*http.Transport).Clone())
	if err != nil {
		t.Fatal(err)
	}
	return c, srv
}

var v150, _ = protocol.ParseVersion("1.5.0")

func TestDownload(t *testing.T) {
	t.Parallel()
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases/download/v1.5.0/SHA256SUMS" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("sums"))
	}))
	var b bytes.Buffer
	if err := c.Download(context.Background(), v150, "SHA256SUMS", 100, &b); err != nil || b.String() != "sums" {
		t.Fatalf("Download = %q, %v", b.String(), err)
	}
	if err := c.Download(context.Background(), v150, "missing", 100, &b); !errors.Is(err, ErrStatus) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestDownloadBounded(t *testing.T) {
	t.Parallel()
	c, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(strings.Repeat("x", 200))) // chunked, no length up front
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte(strings.Repeat("x", 200)))
	}))
	if err := c.Download(context.Background(), v150, "big", 300, &bytes.Buffer{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized: %v", err)
	}
}

// KIN-232: only https: neither the base nor a redirect may downgrade to plain http.
func TestHTTPSOnly(t *testing.T) {
	t.Parallel()
	if _, err := New("http://github.com/x/", nil); !errors.Is(err, ErrInsecure) {
		t.Fatalf("http base: %v", err)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("evil")) }))
	t.Cleanup(plain.Close)
	c, _ := client(t, http.RedirectHandler(plain.URL+"/x", http.StatusFound))
	if err := c.Download(context.Background(), v150, "SHA256SUMS", 100, &bytes.Buffer{}); !errors.Is(err, ErrInsecure) {
		t.Fatalf("redirect to http: %v", err)
	}
}

// KIN-259: a redirect may lead only to the base host or GitHub's release asset hosts, never to any https host.
func TestRedirectHostAllowlist(t *testing.T) {
	t.Parallel()
	for host, ok := range map[string]bool{
		"release-assets.githubusercontent.com": true,
		"objects.githubusercontent.com":        true,
		"github.com":                           false, // not the base host here (the test server is)
		"evil.example":                         false,
		"githubusercontent.com.evil.example":   false,
		"raw.githubusercontent.com":            false,
	} {
		if got := allowedRedirect("127.0.0.1:443", host); got != ok {
			t.Errorf("allowedRedirect(%q) = %v, want %v", host, got, ok)
		}
	}
	if !allowedRedirect("github.com", "github.com") || !allowedRedirect("GitHub.com", "github.com:443") {
		t.Error("the base host is allowed")
	}
	// End to end: the test server redirects to another https host, which the client refuses before connecting.
	c, _ := client(t, http.RedirectHandler("https://evil.example/x", http.StatusFound))
	if err := c.Download(context.Background(), v150, "SHA256SUMS", 100, &bytes.Buffer{}); !errors.Is(err, ErrRedirectHost) {
		t.Fatalf("redirect to another host: %v", err)
	}
	// A redirect to the base host itself is followed.
	c2, _ := client(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			_, _ = w.Write([]byte("sums"))
			return
		}
		http.Redirect(w, r, "https://"+r.Host+"/moved", http.StatusFound)
	}))
	var b bytes.Buffer
	if err := c2.Download(context.Background(), v150, "SHA256SUMS", 100, &b); err != nil || b.String() != "sums" {
		t.Fatalf("same-host redirect = %q, %v", b.String(), err)
	}
}

// KIN-259 review: only the default https port on GitHub's asset hosts, only the base's own port on the base host.
func TestRedirectPorts(t *testing.T) {
	t.Parallel()
	for host, ok := range map[string]bool{
		"objects.githubusercontent.com:443":  true,
		"objects.githubusercontent.com:8443": false,
		"github.com:443":                     true,
		"github.com:8443":                    false,
	} {
		if got := allowedRedirect("github.com", host); got != ok {
			t.Errorf("allowedRedirect(github.com, %q) = %v, want %v", host, got, ok)
		}
	}
	if !allowedRedirect("127.0.0.1:4443", "127.0.0.1:4443") || allowedRedirect("127.0.0.1:4443", "127.0.0.1:5555") {
		t.Error("the base host keeps its own port")
	}
}
