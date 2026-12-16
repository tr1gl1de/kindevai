package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

func testAssets() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("<html>app</html>")},
		"assets/app-1.js":  {Data: []byte("console.log(1)")},
		"favicon.svg":      {Data: []byte("<svg/>")},
		"assets/style.css": {Data: []byte("body{}")},
	}
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return rec
}

func TestHealth(t *testing.T) {
	t.Parallel()
	h := New(Options{Version: "v-test", Assets: testAssets()})
	rec := do(t, h, http.MethodGet, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" || body["version"] != "v-test" {
		t.Fatalf("body = %v", body)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff header = %q", got)
	}
}

func TestRouting(t *testing.T) {
	t.Parallel()
	h := New(Options{Assets: testAssets()})
	tests := []struct {
		name, method, target string
		wantCode             int
		wantBody             string
		wantCache            string
	}{
		{"root serves index", http.MethodGet, "/", 200, "<html>app</html>", "no-cache"},
		{"client route falls back to index", http.MethodGet, "/projects/42", 200, "<html>app</html>", "no-cache"},
		{"explicit index", http.MethodGet, "/index.html", 200, "<html>app</html>", "no-cache"},
		{"hashed asset is immutable", http.MethodGet, "/assets/app-1.js", 200, "console.log(1)", "public, max-age=31536000, immutable"},
		{"root file", http.MethodGet, "/favicon.svg", 200, "<svg/>", ""},
		{"missing asset is 404", http.MethodGet, "/assets/missing.js", 404, "", ""},
		{"dot segments are redirected to the clean path", http.MethodGet, "/../../etc/passwd", 307, "", ""},
		{"encoded traversal stays inside assets", http.MethodGet, "/assets/..%2f..%2fetc%2fpasswd", 200, "<html>app</html>", "no-cache"},
		{"unknown api is JSON 404", http.MethodGet, "/api/nope", 404, `"error":"not_found"`, "no-store"},
		{"health wrong method", http.MethodPost, "/api/health", 405, `"error":"method_not_allowed"`, "no-store"},
		{"spa rejects POST", http.MethodPost, "/projects", 405, "", ""},
		{"HEAD on route", http.MethodHead, "/projects", 200, "", "no-cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := do(t, h, tt.method, tt.target)
			if rec.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.wantBody != "" && !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Fatalf("body = %q, want to contain %q", rec.Body.String(), tt.wantBody)
			}
			if tt.wantCache != "" && rec.Header().Get("Cache-Control") != tt.wantCache {
				t.Fatalf("Cache-Control = %q, want %q", rec.Header().Get("Cache-Control"), tt.wantCache)
			}
		})
	}
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()
	h := New(Options{Assets: testAssets()})
	for _, target := range []string{"/", "/api/health", "/assets/app-1.js"} {
		rec := do(t, h, http.MethodGet, target)
		csp := rec.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "object-src 'none'", "base-uri 'none'", "frame-ancestors 'self' https://web.telegram.org"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", target, csp, want)
			}
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: nosniff = %q", target, got)
		}
	}
}

func TestHealthMethodNotAllowedHasAllow(t *testing.T) {
	t.Parallel()
	rec := do(t, New(Options{Assets: testAssets()}), http.MethodDelete, "/api/health")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") == "" {
		t.Fatalf("status = %d, Allow = %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestMiddlewareWrapsRoutes(t *testing.T) {
	t.Parallel()
	mw := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/health" {
				http.Error(w, "blocked", http.StatusTeapot)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	h := New(Options{Assets: testAssets(), Middleware: mw})
	if rec := do(t, h, http.MethodGet, "/api/health"); rec.Code != http.StatusTeapot {
		t.Fatalf("middleware not applied: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/api/health"); rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("security headers must wrap the middleware too")
	}
}

// KIN-383: password managers open /.well-known/change-password and probe a name that must not exist.
func TestWellKnown(t *testing.T) {
	t.Parallel()
	h := New(Options{Assets: testAssets()})
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		rec := do(t, h, m, "/.well-known/change-password")
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/account/security" {
			t.Errorf("%s change-password = %d to %q", m, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := do(t, h, http.MethodPost, "/.well-known/change-password"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST change-password = %d", rec.Code)
	}
	for _, p := range []string{"resource-that-should-not-exist-whose-status-code-should-not-be-200", "", "change-password/x"} {
		if rec := do(t, h, http.MethodGet, "/.well-known/"+p); rec.Code != http.StatusNotFound {
			t.Errorf("/.well-known/%s = %d, want 404", p, rec.Code)
		}
	}
}

type routeModule struct{}

func (routeModule) Register(mux httpx.Router) {
	mux.HandleFunc("POST /api/m/one", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
}

// Routes lists what modules and the server register, and the recording does not change routing (KIN-461).
func TestRoutesReportsEveryRegisteredPattern(t *testing.T) {
	t.Parallel()
	var got []string
	h := New(Options{Assets: testAssets(), Modules: []Module{routeModule{}}, Routes: func(p []string) { got = p }})
	for _, want := range []string{"/api/health", "POST /api/m/one", "/api/", "/"} {
		if !slices.Contains(got, want) {
			t.Errorf("routes %v lack %q", got, want)
		}
	}
	if rec := do(t, h, http.MethodPost, "/api/m/one"); rec.Code != http.StatusNoContent {
		t.Errorf("POST /api/m/one = %d, want 204", rec.Code)
	}
}
