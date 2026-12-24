package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// KIN-578: the web app manifest is served as such (the system's MIME table may not know .webmanifest), under the same
// CSP, and is revalidated on every use, as are its icons.
func TestWebAppManifest(t *testing.T) {
	t.Parallel()
	h := New(Options{Assets: fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html>")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Kindevai"}`)},
		"icon-192.png":         {Data: []byte("png")},
	}})
	for target, contentType := range map[string]string{
		"/manifest.webmanifest": "application/manifest+json",
		"/icon-192.png":         "image/png",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", target, w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != contentType {
			t.Errorf("%s: Content-Type %q, want %q", target, got, contentType)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control %q, want no-cache", target, got)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "manifest-src") {
			t.Errorf("%s: CSP %q must allow the manifest through default-src 'self'", target, csp)
		}
	}
}
