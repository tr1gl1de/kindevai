package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// fakeGitHub knows the Apps 42 and 43; each is installed on acme/api where installed says so.
type fakeGitHub struct {
	mu        sync.Mutex
	installed map[string]int64
}

func (g *fakeGitHub) install(appID string, id int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.installed[appID] = id
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var claims struct {
		Iss string `json:"iss"`
	}
	if parts := strings.Split(r.Header.Get("Authorization"), "."); len(parts) == 3 {
		b, _ := base64.RawURLEncoding.DecodeString(parts[1])
		_ = json.Unmarshal(b, &claims)
	}
	id, known := g.installed[claims.Iss]
	w.Header().Set("Content-Type", "application/json")
	switch {
	case !known:
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"A JSON web token could not be decoded"}`))
	case r.URL.Path == "/app":
		_, _ = w.Write([]byte(`{"slug":"app-` + claims.Iss + `"}`))
	case r.URL.Path == "/app/installations" && id == 0:
		_, _ = w.Write([]byte(`[]`))
	case r.URL.Path == "/app/installations":
		_, _ = w.Write([]byte(`[{"id":` + strconv.FormatInt(id, 10) + `,"account":{"login":"acme"},"permissions":{"contents":"write","pull_requests":"write","checks":"read","metadata":"read"}}]`))
	case r.URL.Path == "/repos/acme/api/installation" && id != 0:
		_, _ = w.Write([]byte(`{"id":` + strconv.FormatInt(id, 10) + `}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}
}

// KIN-613 end to end with the real outbox, database and client: the App in use fails, its circuit is open and its queue
// due. The test of a new App runs all the same, a refusal says nothing about the App in use, an App that would take a
// repository away waits, and once installed it takes over and gets what waited.
func TestNewGitHubAppIsTestedWhileTheOldOneFails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	gh := &fakeGitHub{installed: map[string]int64{"42": 7, "43": 0}}
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	var mu sync.Mutex
	now := time.Now()
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	pass := func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }
	ob := messaging.NewOutbox(e.db, messaging.Config{Now: clock, BreakerThreshold: 3})
	e.svc.Outbox, e.svc.Now = ob, clock
	e.gh.Outbox, e.gh.Health, e.gh.Now, e.gh.API = ob, ob.Health(), clock, &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
	delivered := 0
	ob.Handle(app.TopicGitHubCandidateCheck, e.gh.HandleGitHubCandidateCheck)
	ob.Handle(app.TopicRepositorySync, func(context.Context, messaging.Delivery) error { return nil })
	ob.Handle("github.write", func(ctx context.Context, _ messaging.Delivery) error {
		if c, err := e.gh.AppCredentials(ctx); err != nil || c.AppID == 42 {
			return errors.Join(err, errors.New("connection refused"))
		}
		mu.Lock()
		defer mu.Unlock()
		delivered++
		return nil
	})
	poll := func(n int) {
		t.Helper()
		for range n {
			if _, err := ob.Poll(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.configureGitHub(t)
	repo, err := domain.NewRepository("r1", "p1", "acme", "api", "", now)
	if err != nil {
		t.Fatal(err)
	}
	store := sqlite.New(e.db)
	if err := store.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	repo.GitHub.InstallationID = 7
	if err := store.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		if err := ob.Enqueue(ctx, messaging.Message{Adapter: app.AdapterGitHub, Topic: "github.write", Key: "w" + strconv.Itoa(i), Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	poll(3)
	pass(20 * time.Second) // the retries are due, the circuit is still open
	state := func() messaging.State { return ob.Health().Status(app.AdapterGitHub).State }
	if state() != messaging.StateCircuitOpen {
		t.Fatalf("health %s", state())
	}
	const path = "/api/integrations/github"
	put := func(id string) {
		t.Helper()
		w := e.do(t, "owner", "PUT", path, GitHubRequest{AppID: id, PrivateKey: keyPEM(), WebhookSecret: "another-webhook-secret"})
		if g := decode[GitHub](t, w); w.Code != http.StatusOK || g.AppID != 42 || g.Candidate == nil || g.Candidate.State != "testing" || !g.Candidate.WebhookSecret {
			t.Fatalf("put %s: %d %s", id, w.Code, w.Body)
		}
		poll(1)
	}
	shown := func() GitHub {
		t.Helper()
		w := e.do(t, "owner", "GET", "/api/integrations", nil)
		if strings.Contains(w.Body.String(), "PRIVATE KEY") || strings.Contains(w.Body.String(), "another-webhook-secret") {
			t.Fatal("the answer carries a credential")
		}
		return *decode[Integrations](t, w).GitHub
	}

	put("666")
	if g := shown(); g.AppID != 42 || g.Candidate == nil || g.Candidate.State != "refused" || g.Candidate.Check.Code != "unauthorized" {
		t.Fatalf("refused: %+v", g.Candidate)
	}
	if state() != messaging.StateCircuitOpen {
		t.Fatal("a refused candidate closed the circuit of the App in use")
	}

	put("43")
	g := shown()
	if g.AppID != 42 || g.Candidate == nil || g.Candidate.State != "waiting" || g.Candidate.Slug != "app-43" || g.Candidate.WaitsUntil == nil ||
		len(g.Candidate.Losing) != 1 || g.Candidate.Losing[0].FullName != "acme/api" || g.Candidate.Losing[0].Reason != "not_installed" {
		t.Fatalf("waiting: %+v", g.Candidate)
	}
	if w := e.do(t, "bob", "POST", path+"/candidate/use", GitHubCandidateRequest{AppID: 43, Losing: g.Candidate.Losing}); w.Code != http.StatusForbidden {
		t.Fatalf("member: %d", w.Code)
	}
	if w := e.do(t, "owner", "POST", path+"/candidate/use", GitHubCandidateRequest{AppID: 43}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "candidate_changed") {
		t.Fatalf("losses the Owner did not see: %d %s", w.Code, w.Body)
	}

	// Agreed, but tested again first; the page sees that it is on its way.
	if w := e.do(t, "owner", "POST", path+"/candidate/use", GitHubCandidateRequest{AppID: 43, Losing: g.Candidate.Losing}); w.Code != http.StatusAccepted {
		t.Fatalf("use: %d %s", w.Code, w.Body)
	} else if v := decode[GitHub](t, w); v.AppID != 42 || v.Candidate.State != "testing" || !v.Candidate.Switching || v.Candidate.Changed {
		t.Fatalf("use: %+v", v.Candidate)
	}

	gh.install("43", 70)
	if w := e.do(t, "owner", "POST", path+"/candidate/check", GitHubCandidateRequest{AppID: 43}); w.Code != http.StatusAccepted {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	poll(1)
	if g := shown(); g.AppID != 43 || g.Candidate != nil || g.Check.Status != "ok" {
		t.Fatalf("accepted: %+v", g)
	}
	if state() != messaging.StateOK {
		t.Fatalf("the new App starts as %s", state())
	}
	if r, err := store.RepositoryByID(ctx, "r1"); err != nil || r.GitHub.InstallationID != 70 {
		t.Fatalf("installation %+v %v", r.GitHub, err)
	}
	var left int
	if err := e.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM integration_secrets WHERE name LIKE '%candidate'").Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d candidate secrets left: %v", left, err)
	}
	poll(5)
	if delivered != 4 {
		t.Fatalf("delivered with the new App: %d", delivered)
	}

	put42 := e.do(t, "owner", "PUT", path, GitHubRequest{AppID: "42", PrivateKey: keyPEM()})
	gh.install("42", 0)
	poll(1)
	if g := shown(); put42.Code != http.StatusOK || g.Candidate == nil || g.Candidate.State != "waiting" {
		t.Fatalf("back to 42: %+v", g.Candidate)
	}
	if w := e.do(t, "owner", "POST", path+"/candidate/discard", GitHubCandidateRequest{AppID: 42}); w.Code != http.StatusOK || decode[GitHub](t, w).Candidate != nil {
		t.Fatalf("discard: %d %s", w.Code, w.Body)
	}
	if strings.Contains(e.logs.String(), "PRIVATE KEY") {
		t.Fatal("logs carry a key")
	}
}
