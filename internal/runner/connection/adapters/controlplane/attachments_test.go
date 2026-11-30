package controlplane

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
)

// AC (KIN-124): the runner downloads an attachment with its bearer token from the attachment path; a refusal, a
// redirect (the token must not travel) or a body over the size fails.
func TestDownloadAttachment(t *testing.T) {
	t.Parallel()
	var redirected atomic.Bool
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/elsewhere":
			redirected.Store(true)
		case r.URL.Path != protocol.AttachmentPath+"att1" && r.URL.Path != protocol.AttachmentPath+"moved":
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(http.StatusUnauthorized)
		case strings.HasSuffix(r.URL.Path, "moved"):
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		default:
			_, _ = w.Write([]byte("hello"))
		}
	}))
	t.Cleanup(ts.Close)
	srv, err := domain.ParseServerURL(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := New()
	c.rootCAs = ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	var b bytes.Buffer
	if err := c.DownloadAttachment(t.Context(), srv, "att1", "tok", &b, 5); err != nil || b.String() != "hello" {
		t.Fatalf("download %q %v", b.String(), err)
	}
	if err := c.DownloadAttachment(t.Context(), srv, "att1", "bad", &bytes.Buffer{}, 5); !errors.Is(err, ErrAttachmentRefused) {
		t.Fatalf("refused: %v", err)
	}
	if err := c.DownloadAttachment(t.Context(), srv, "att1", "tok", &bytes.Buffer{}, 4); err == nil {
		t.Fatal("oversized body accepted")
	}
	if err := c.DownloadAttachment(t.Context(), srv, "moved", "tok", &bytes.Buffer{}, 5); !errors.Is(err, ErrAttachmentRefused) || redirected.Load() {
		t.Fatalf("redirect followed: %v %v", err, redirected.Load())
	}
}
