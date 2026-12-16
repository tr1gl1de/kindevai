package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

const (
	panelOrigin  = "http://localhost:8080"
	manifestCode = "a180b1a3d263c81bc6441d7b990bae27d4c10679"
)

// manifestGitHub is GitHub's side of the manifest flow: the web page that takes the manifest and gives a one-time
// code, and the API that converts the code, answers as the App and lists its installations.
type manifestGitHub struct {
	t         *testing.T
	mu        sync.Mutex
	manifest  domain.AppManifest
	path      string
	code      string
	installed bool
}

func (g *manifestGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/settings/apps/new"):
		if err := json.Unmarshal([]byte(r.FormValue("manifest")), &g.manifest); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		g.path, g.code = r.URL.Path, manifestCode
		http.Redirect(w, r, g.manifest.RedirectURL+"?"+url.Values{"code": {g.code}, "state": {r.URL.Query().Get("state")}}.Encode(), http.StatusFound)
	case r.URL.Path == "/app-manifests/"+manifestCode+"/conversions" && g.code != "":
		g.code = ""
		w.WriteHeader(http.StatusCreated)
		var hook any
		if g.manifest.HookAttributes != nil {
			hook = whSecret
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 77, "slug": "kindevai-x", "pem": keyPEM(), "webhook_secret": hook})
	case r.URL.Path == "/app":
		_, _ = io.WriteString(w, `{"slug":"kindevai-x"}`)
	case r.URL.Path == "/app/installations":
		list := "[]"
		if g.installed {
			list = `[{"id":7,"account":{"login":"acme"},"html_url":"https://github.com/organizations/acme/settings/installations/7",
				"permissions":{"contents":"write","pull_requests":"write","checks":"read","metadata":"read"}}]`
		}
		_, _ = io.WriteString(w, list)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type manifestEnv struct {
	*env
	gitHub  *manifestGitHub
	web     *httptest.Server
	granted int // step-up grants left
	asked   int
}

func newManifestEnv(t *testing.T) *manifestEnv {
	t.Helper()
	e := &manifestEnv{env: newEnv(t), gitHub: &manifestGitHub{t: t}}
	e.web = httptest.NewServer(e.gitHub)
	t.Cleanup(e.web.Close)
	e.gh.API = &github.Client{BaseURL: e.web.URL, HTTP: e.web.Client()}
	e.gh.Manifests = app.ManifestConfig{Store: sqlite.New(e.db), WebURL: e.web.URL, NewState: rand.Text}
	e.outbox.Handle(app.TopicManifestExchange, e.gh.HandleManifestExchange)
	e.outbox.OnDead(app.TopicManifestExchange, e.gh.ManifestExchangeDead)
	e.outbox.Handle(app.TopicGitHubCheck, e.gh.HandleGitHubCheck)
	e.handler.SessionHash = func(r *http.Request) []byte { return []byte(r.Header.Get("X-Test-Session")) }
	e.handler.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if action, _, _ := strings.Cut(scope(r), ":"); guardedActions[action] { // KIN-441 guards: the default fake
				e.env.stepUp(scope, next).ServeHTTP(w, r)
				return
			}
			e.asked++
			if e.granted == 0 || scope(r) != "github_app:connect" {
				httpx.WriteError(w, http.StatusForbidden, "step_up_required", "confirm")
				return
			}
			e.granted--
			next.ServeHTTP(w, r)
		})
	}
	return e
}

func (e *manifestEnv) as(t *testing.T, user, session, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, rd)
	req.Host = "localhost:8080"
	req.Header.Set("Origin", panelOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", user)
	req.Header.Set("X-Test-Session", session)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

const manifestPath = "/api/integrations/github/manifest"

var (
	formRE   = regexp.MustCompile(`<form method="post" action="([^"]+)"><input type="hidden" name="manifest" value="([^"]+)">`)
	styleRE  = regexp.MustCompile(`<style>(.*)</style>`)
	scriptRE = regexp.MustCompile(`<script>(.*)</script>`)
)

// viaGitHub starts a flow, opens the hand-over page, submits its form to the fake GitHub and returns what GitHub's
// redirect carries.
func (e *manifestEnv) viaGitHub(t *testing.T, req ManifestRequest) (code, state string) {
	t.Helper()
	e.granted = 1
	w := e.as(t, "owner", "a", "POST", manifestPath, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	page := e.as(t, "owner", "a", "GET", decode[ManifestStarted](t, w).Path, nil)
	form := formRE.FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || form == nil {
		t.Fatalf("hand-over page: %d %s", page.Code, page.Body)
	}
	c := *e.web.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	post, _ := http.NewRequestWithContext(t.Context(), "POST", html.UnescapeString(form[1]),
		strings.NewReader(url.Values{"manifest": {html.UnescapeString(form[2])}}.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(post)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	loc, err := resp.Location()
	if err != nil || !strings.HasPrefix(loc.String(), panelOrigin+"/integrations/github/callback?") {
		t.Fatalf("redirect: %v %v", loc, err)
	}
	return loc.Query().Get("code"), loc.Query().Get("state")
}

func (e *manifestEnv) deliver(t *testing.T) {
	t.Helper()
	for {
		n, err := e.outbox.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// AC: the whole flow against a fake GitHub — create, return, exchange, "not installed", then installed. The key never
// reaches a response or the log.
func TestManifestFlow(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	code, state := e.viaGitHub(t, ManifestRequest{Organization: "acme", Administration: true, Webhook: true})
	if g := e.gitHub; g.path != "/organizations/acme/settings/apps/new" || g.manifest.Permissions["administration"] != "write" ||
		g.manifest.HookAttributes != nil { // the panel has no public address: the wish for a webhook is ignored
		t.Fatalf("GitHub got %s %+v", g.path, g.manifest)
	}
	w := e.as(t, "owner", "a", "POST", manifestPath+"/return", ManifestReturn{Code: code, State: state})
	if w.Code != http.StatusAccepted || decode[Manifest](t, w).Flow.Status != "exchanging" {
		t.Fatalf("return: %d %s", w.Code, w.Body)
	}
	e.deliver(t)
	seen := w.Body.String()
	view := func() GitHub {
		w := e.as(t, "owner", "a", "GET", "/api/integrations", nil)
		seen += w.Body.String()
		return *decode[Integrations](t, w).GitHub
	}
	gh := view()
	if gh.AppID != 77 || gh.Slug != "kindevai-x" || gh.Check.Status != "ok" || gh.WebhookSecret.Set || gh.Installations == nil || len(gh.Installations) != 0 {
		t.Fatalf("created, not installed: %+v", gh)
	}
	e.gitHub.mu.Lock()
	e.gitHub.installed = true
	e.gitHub.mu.Unlock()
	if w := e.as(t, "owner", "a", "POST", "/api/integrations/github/check", nil); w.Code != http.StatusAccepted {
		t.Fatalf("check: %d", w.Code)
	}
	e.deliver(t)
	if gh = view(); len(gh.Installations) != 1 || gh.Installations[0].Account != "acme" || len(gh.Installations[0].Missing) != 0 || gh.Installations[0].Runners {
		t.Fatalf("installed: %+v", gh.Installations)
	}
	seen += e.as(t, "owner", "a", "GET", manifestPath, nil).Body.String() + e.logs.String()
	var stored string
	if err := e.db.QueryRowContext(t.Context(), `SELECT coalesce(group_concat(payload), '') FROM outbox_events`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"PRIVATE KEY", manifestCode, state} {
		if strings.Contains(seen, leak) || strings.Contains(stored, leak) {
			t.Fatalf("%.12s leaked", leak)
		}
	}
	// The state is used up.
	if w := e.as(t, "owner", "a", "POST", manifestPath+"/return", ManifestReturn{Code: code, State: state}); w.Code != http.StatusConflict {
		t.Fatalf("replay: %d %s", w.Code, w.Body)
	}
}

// AC: Owner only, with a step-up; a refused start does not use up the grant.
func TestManifestStartNeedsOwnerAndStepUp(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	if w := e.as(t, "bob", "b", "POST", manifestPath, ManifestRequest{}); w.Code != http.StatusForbidden || e.asked != 0 {
		t.Fatalf("member: %d asked=%d", w.Code, e.asked)
	}
	if w := e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{Organization: "a/b"}); w.Code != http.StatusUnprocessableEntity || e.asked != 0 {
		t.Fatalf("bad organisation: %d asked=%d", w.Code, e.asked)
	}
	if w := e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{}); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
		t.Fatalf("without a step-up: %d %s", w.Code, w.Body)
	}
	e.configureGitHub(t)
	e.granted = 1
	if w := e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{}); w.Code != http.StatusConflict || e.granted != 1 ||
		!strings.Contains(w.Body.String(), "github_app_connected") {
		t.Fatalf("a connected App: %d %s", w.Code, w.Body)
	}
	if w := e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{ReplaceAppID: 42}); w.Code != http.StatusCreated {
		t.Fatalf("confirmed replacement: %d %s", w.Code, w.Body)
	}
	e.handler.StepUp = nil
	if w := e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{ReplaceAppID: 42}); w.Code != http.StatusForbidden {
		t.Fatalf("no step-up wired: %d", w.Code)
	}
}

// AC: another session's return is refused and does not burn the Owner's state.
func TestManifestReturnFromAnotherSessionIsRefused(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	code, state := e.viaGitHub(t, ManifestRequest{})
	for _, c := range []struct{ user, session, state string }{{"owner", "other", state}, {"owner", "a", "forged"}} {
		w := e.as(t, c.user, c.session, "POST", manifestPath+"/return", ManifestReturn{Code: code, State: c.state})
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "manifest_state") {
			t.Fatalf("%+v: %d %s", c, w.Code, w.Body)
		}
	}
	if w := e.as(t, "owner", "a", "POST", manifestPath+"/return", ManifestReturn{Code: code, State: state}); w.Code != http.StatusAccepted {
		t.Fatalf("the rightful return: %d %s", w.Code, w.Body)
	}
}

// AC: only the hand-over page may send a form to GitHub, and it can do nothing else.
func TestHandoverPagePolicy(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	e.granted = 1
	path := decode[ManifestStarted](t, e.as(t, "owner", "a", "POST", manifestPath, ManifestRequest{})).Path
	w := e.as(t, "owner", "a", "GET", path+"?lang=ru", nil)
	page := w.Body.String()
	style, script := styleRE.FindStringSubmatch(page), scriptRE.FindStringSubmatch(page)
	if style == nil || script == nil || !strings.Contains(page, `lang="ru"`) {
		t.Fatalf("page: %s", page)
	}
	want := fmt.Sprintf("default-src 'none'; style-src %s; script-src %s; form-action %s; base-uri 'none'; frame-ancestors 'none'",
		cspHash(style[1]), cspHash(script[1]), e.web.URL)
	if got := w.Header().Get("Content-Security-Policy"); got != want {
		t.Fatalf("CSP\n%s\nwant\n%s", got, want)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Fatalf("headers: %v", w.Header())
	}
	for _, c := range [][2]string{{"other", path}, {"a", manifestPath + "/unknown/go"}} {
		if w := e.as(t, "owner", c[0], "GET", c[1], nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/integrations" {
			t.Fatalf("%v: %d %s", c, w.Code, w.Body)
		}
	}
	// Dropped by the Owner: the page does not lead to GitHub any more.
	if w := e.as(t, "owner", "a", "DELETE", manifestPath, nil); w.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d", w.Code)
	}
	if w := e.as(t, "owner", "a", "GET", path, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("after cancel: %d", w.Code)
	}
}
