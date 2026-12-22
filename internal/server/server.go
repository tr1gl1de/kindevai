// Package server wires the Control Plane HTTP API and the embedded Dashboard.
package server

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Options configures the HTTP handler.
type Options struct {
	Version string
	// Demo: the data directory holds the fake demo dataset (KIN-154); /api/health says so and the UI shows a banner.
	Demo    bool
	Assets  fs.FS // site root with index.html; see web.Assets
	Logger  *slog.Logger
	Modules []Module // bounded-context HTTP adapters
	// Middleware wraps all routes (authentication, CSRF); security headers are applied outside it.
	Middleware func(http.Handler) http.Handler
	// Routes, when set, receives the patterns registered by every module and by this package, once, after registration
	// (KIN-461: a test lists the routes the served Control Plane really has). It gets a copy of the list, never the
	// router, so it cannot add routes; production leaves it nil and routing is unchanged.
	Routes func(patterns []string)
}

// health is the body of GET /api/health.
type health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	Demo    bool   `json:"demo,omitempty"`
}

// Module registers a bounded context's API routes (under /api/).
type Module interface {
	Register(mux httpx.Router)
}

// New returns the root HTTP handler.
func New(opts Options) http.Handler {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	serveMux := http.NewServeMux()
	var mux httpx.Router = serveMux
	var rec *recorder
	if opts.Routes != nil {
		rec = &recorder{next: serveMux}
		mux = rec
	}
	mux.Handle("/api/health", httpx.Allow([]string{http.MethodGet, http.MethodHead}, func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, health{Status: "ok", Version: opts.Version, Demo: opts.Demo})
	}))
	for _, m := range opts.Modules {
		m.Register(mux)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "unknown API endpoint")
	})
	// Password managers open change-password, and probe a name that must not exist before they trust it (KIN-383,
	// https://w3c.github.io/webappsec-change-password-url/). A signed-out person signs in there first.
	mux.Handle("/.well-known/change-password", httpx.Allow([]string{http.MethodGet, http.MethodHead}, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/account/security", http.StatusFound)
	}))
	mux.Handle("/.well-known/", http.NotFoundHandler())
	mux.Handle("/", spa(opts.Assets))
	if rec != nil {
		opts.Routes(slices.Clone(rec.patterns))
	}
	var h http.Handler = serveMux
	if opts.Middleware != nil {
		h = opts.Middleware(h)
	}
	return securityHeaders(h)
}

// spa serves static files from assets and falls back to index.html for client-side routes.
func spa(assets fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		st, err := fs.Stat(assets, name)
		switch {
		case err == nil && !st.IsDir() && name != "index.html":
			if strings.HasPrefix(name, "assets/") { // Vite emits content-hashed names here
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else { // fixed names (the manifest, the icons): ask again, so a new build is seen
				w.Header().Set("Cache-Control", "no-cache")
			}
			if path.Ext(name) == ".webmanifest" { // not in every system's MIME table (KIN-578)
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			http.ServeFileFS(w, r, assets, name) //nolint:gosec // G703: name is path.Clean'ed and served from an fs.FS, which rejects ".."
			return
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		case path.Ext(name) != "" && name != "index.html":
			// A missing file with an extension is a broken asset link, not a client route.
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		serveIndex(w, r, assets)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, assets fs.FS) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		http.Error(w, "dashboard not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}

// contentSecurityPolicy allows only same-origin resources. Framing is limited to the Telegram web client,
// which hosts the Mini App in an iframe; native Telegram clients use a webview and are unaffected.
const contentSecurityPolicy = "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'self' https://web.telegram.org"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// recorder remembers every pattern registered through it and passes the route on to the real mux.
type recorder struct {
	next     httpx.Router
	patterns []string
}

func (r *recorder) Handle(pattern string, h http.Handler) {
	r.patterns = append(r.patterns, pattern)
	r.next.Handle(pattern, h)
}

func (r *recorder) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.patterns = append(r.patterns, pattern)
	r.next.HandleFunc(pattern, h)
}
