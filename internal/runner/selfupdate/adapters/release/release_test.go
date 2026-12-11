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
