package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// One-click GitHub App (KIN-280). POST /api/integrations/github/manifest opens a flow (Owner, step-up) and answers with
// the hand-over page's path; GET …/manifest/{flow}/go is that page: the only one of the panel whose CSP lets a form go
// to GitHub. GitHub returns the Owner to the dashboard's callback page, which posts code and state to …/manifest/return:
// the session cookie is SameSite=Strict, so it does not come with a navigation from github.com.

// ManifestScope is the step-up scope of creating (or replacing) the GitHub App.
const ManifestScope = "github_app:connect"

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// Manifest is GET /api/integrations/github/manifest.
type Manifest struct {
	Available bool          `json:"available"`
	Reason    string        `json:"reason,omitempty"` // not available: enterprise | demo
	Webhook   bool          `json:"webhook"`          // the panel has a public address, so the App can have a webhook
	Flow      *ManifestFlow `json:"flow"`
}

// ManifestFlow is the last attempt to create the App.
type ManifestFlow struct {
	ID             string    `json:"id"`
	Status         string    `json:"status"` // open | exchanging | done | failed
	Code           string    `json:"code,omitempty"`
	Organization   string    `json:"organization,omitempty"`
	Administration bool      `json:"administration"`
	Webhook        bool      `json:"webhook"`
	ReplacesAppID  int64     `json:"replacesAppId,omitempty"`
	ExpiresAt      time.Time `json:"expiresAt"`
}

// ManifestRequest is POST /api/integrations/github/manifest. replaceAppId names the connected App the Owner agreed to
// replace; without it a connected App answers 409 github_app_connected.
type ManifestRequest struct {
	Organization   string `json:"organization"`
	Administration bool   `json:"administration"`
	Webhook        bool   `json:"webhook"`
	ReplaceAppID   int64  `json:"replaceAppId"`
}

// ManifestStarted is the 201 answer: where the browser goes next.
type ManifestStarted struct {
	Path string `json:"path"`
}

// ManifestReturn is POST /api/integrations/github/manifest/return.
type ManifestReturn struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

func (h *Handler) registerManifest(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/integrations/github/manifest", h.manifest)
	mux.HandleFunc("POST /api/integrations/github/manifest", h.startManifest)
	mux.HandleFunc("DELETE /api/integrations/github/manifest", h.cancelManifest)
	mux.HandleFunc("GET /api/integrations/github/manifest/{flow}/go", h.leaveForGitHub)
	mux.HandleFunc("POST /api/integrations/github/manifest/return", h.returnFromGitHub)
}

func (h *Handler) session(r *http.Request) []byte {
	if h.SessionHash == nil {
		return nil
	}
	return h.SessionHash(r)
}

func manifestView(v app.ManifestView) Manifest {
	out := Manifest{Available: v.Available, Reason: v.Reason, Webhook: v.Webhook}
	if f := v.Flow; f != nil {
		out.Flow = &ManifestFlow{ID: f.ID, Status: string(f.Status), Code: f.Code, Organization: f.Organization,
			Administration: f.Administration, Webhook: f.Webhook, ReplacesAppID: f.ReplacesAppID, ExpiresAt: f.ExpiresAt}
	}
	return out
}

func (h *Handler) failManifest(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrManifestState):
		httpx.WriteError(w, http.StatusConflict, "manifest_state", "this return from GitHub does not belong to an open request of this session")
	case errors.Is(err, domain.ErrManifestBusy):
		httpx.WriteError(w, http.StatusConflict, "manifest_busy", "the previous App is being connected")
	case errors.Is(err, domain.ErrAppConnected):
		httpx.WriteError(w, http.StatusConflict, "github_app_connected", "a GitHub App is connected: confirm replacing it")
	case errors.Is(err, domain.ErrManifestUnavailable):
		httpx.WriteError(w, http.StatusConflict, "manifest_unavailable", "connect the GitHub App by hand on this installation")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) manifest(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	v, err := gh.Manifest(r.Context(), p)
	if err != nil {
		h.failManifest(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, manifestView(v))
}

func (h *Handler) startManifest(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	var req ManifestRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	in := app.StartManifestInput{ManifestOptions: domain.ManifestOptions{Organization: req.Organization,
		Administration: req.Administration, Webhook: req.Webhook}, ReplaceAppID: req.ReplaceAppID,
		Origin: r.Header.Get("Origin"), Host: r.Host, SessionHash: h.session(r)}
	if err := gh.CheckManifestStart(r.Context(), p, in); err != nil { // before the step-up: a refusal uses up no grant
		h.failManifest(w, err)
		return
	}
	if h.StepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_unavailable", "this action needs a step-up confirmation")
		return
	}
	h.StepUp(func(*http.Request) string { return ManifestScope }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m, err := gh.StartManifest(r.Context(), p, in)
		if err != nil {
			h.failManifest(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusCreated, ManifestStarted{Path: "/api/integrations/github/manifest/" + url.PathEscape(m.ID) + "/go"})
	})).ServeHTTP(w, r)
}

func (h *Handler) cancelManifest(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	if err := gh.CancelManifest(r.Context(), p); err != nil {
		h.failManifest(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) returnFromGitHub(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	var req ManifestReturn
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	v, err := gh.ReturnFromGitHub(r.Context(), p, h.session(r), req.Code, req.State)
	if err != nil {
		h.failManifest(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, manifestView(v))
}

// handoverStyle and handoverScript are the page's only style and script; its CSP allows them by hash. The script sends
// the form at once, except when the Owner came back with the browser's Back button.
const (
	handoverStyle = `body{font:16px/1.5 system-ui,sans-serif;margin:0;display:flex;min-height:100vh;align-items:center;` +
		`justify-content:center;background:#f6f7f9;color:#1b1f24}main{max-width:28rem;padding:2rem;text-align:center}` +
		`h1{font-size:1.25rem}p{color:#454c55}a{color:#1f5fbf}button{font:inherit;min-height:44px;padding:.6rem 1.4rem;border:0;` +
		`border-radius:.4rem;background:#1f5fbf;color:#fff;cursor:pointer}` +
		`@media(prefers-color-scheme:dark){body{background:#15181c;color:#e6e8eb}p{color:#aab1ba}a{color:#8db8f5}}`
	handoverScript = `var n=performance.getEntriesByType("navigation")[0];` +
		`if(!n||n.type!=="back_forward")document.forms[0].submit()`
)

func cspHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// handoverCSP lets the page do one thing: send its form to webURL.
func handoverCSP(webURL string) string {
	return "default-src 'none'; style-src " + cspHash(handoverStyle) + "; script-src " + cspHash(handoverScript) +
		"; form-action " + webURL + "; base-uri 'none'; frame-ancestors 'none'"
}

type handoverText struct{ Lang, Title, Lead, Button, Back string }

var handoverTexts = map[string]handoverText{
	"en": {Lang: "en", Title: "Going to GitHub…", Lead: "GitHub shows the App's name and permissions. Confirm there and you come back here.",
		Button: "Continue to GitHub", Back: "Back to Kindevai"},
	"ru": {Lang: "ru", Title: "Переходим на GitHub…", Lead: "GitHub покажет имя и права приложения. Подтвердите их там, и вы вернётесь сюда.",
		Button: "Продолжить на GitHub", Back: "Вернуться в Kindevai"},
}

var handoverPage = template.Must(template.New("handover").Parse(`<!DOCTYPE html>
<html lang="{{.T.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.T.Title}}</title><style>{{.Style}}</style></head>
<body><main><h1>{{.T.Title}}</h1><p>{{.T.Lead}}</p>
<form method="post" action="{{.Action}}"><input type="hidden" name="manifest" value="{{.Manifest}}"><button type="submit">{{.T.Button}}</button></form>
<p><a href="/integrations">{{.T.Back}}</a></p></main><script>{{.Script}}</script></body></html>
`))

func (h *Handler) leaveForGitHub(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	gh, ok := h.github(w)
	if !ok {
		return
	}
	out, err := gh.LeaveForGitHub(r.Context(), p, h.session(r), r.PathValue("flow"))
	if errors.Is(err, domain.ErrManifestState) { // finished, superseded, overdue or another session: start again there
		http.Redirect(w, r, "/integrations", http.StatusSeeOther)
		return
	}
	if err != nil {
		h.failManifest(w, err)
		return
	}
	lang := "en"
	if r.URL.Query().Get("lang") == "ru" {
		lang = "ru"
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Security-Policy", handoverCSP(gh.Manifests.WebURL))
	hd.Set("X-Frame-Options", "DENY")
	hd.Set("X-Content-Type-Options", "nosniff")
	// With no-referrer the browser posts "Origin: null"; GitHub gets this panel's origin and nothing else.
	hd.Set("Referrer-Policy", "strict-origin")
	_ = handoverPage.Execute(w, struct {
		T                handoverText
		Style            template.CSS
		Script           template.JS
		Action, Manifest string
	}{handoverTexts[lang], handoverStyle, handoverScript, out.Action, out.Manifest})
}
