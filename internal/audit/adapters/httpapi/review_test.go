package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/audit/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

type accounts struct {
	mu     sync.Mutex
	active map[string]bool
}

func (a *accounts) ReviewState(_ context.Context, _ auth.Principal, id string) (domain.ReviewState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[id] {
		return domain.ReviewActive, nil
	}
	return domain.ReviewInactive, nil
}

func (a *accounts) Revoke(_ context.Context, _ auth.Principal, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.active[id] = false
	return nil
}

// reviewSetup serves the review over a real audit table; step-up is granted when X-Test-StepUp names the scope.
func reviewSetup(t *testing.T) (http.Handler, *accounts) {
	t.Helper()
	d := dbtest.Open(t)
	clock := t0
	svc := &app.Service{Repo: sqlite.New(d), Now: func() time.Time { return clock }}
	owner := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	for i, e := range []app.Entry{
		{Actor: app.UserActor(owner), Kind: "user.created", Subject: "user:u2", Details: map[string]string{"login": "mallory"}},
		{Actor: app.UserActor(owner), Kind: "user.created", Subject: "user:u3", Details: map[string]string{"login": "trudy"}},
		{Actor: app.UserActor(owner), Kind: "telegram.linked", Subject: "user:u3"},
	} {
		clock = t0.Add(time.Duration(i+1) * time.Hour)
		if err := svc.Record(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	acc := &accounts{active: map[string]bool{"u2": true, "u3": true}}
	targets := map[domain.ReviewType]app.ReviewTarget{}
	for _, typ := range domain.ReviewTypes { // one fake serves every type (KIN-445: the step-up of each type)
		targets[typ] = acc
	}
	rs := &app.ReviewService{Audit: svc, Targets: targets, Now: func() time.Time { return t0.Add(24 * time.Hour) }}
	stepUp := func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Test-StepUp") != scope(r) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	mux := http.NewServeMux()
	(&httpapi.ReviewHandler{Service: rs, StepUp: stepUp, Handler: &httpapi.Handler{Service: svc}}).Register(mux)
	users := map[string]auth.Principal{"owner": owner, "alice": {UserID: "u9", Login: "alice"}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := users[r.Header.Get("X-Test-User")]; ok {
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		mux.ServeHTTP(w, r)
	}), acc
}

func post(t *testing.T, h http.Handler, user, stepUp, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Test-User", user)
	r.Header.Set("X-Test-StepUp", stepUp)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestReviewAPIListsItemsWithCreatorAndChanges(t *testing.T) {
	t.Parallel()
	h, _ := reviewSetup(t)
	var v httpapi.ReviewView
	since := url.QueryEscape(t0.Add(90 * time.Minute).Format(time.RFC3339))
	if code := get(t, h, "owner", "/api/audit/review?since="+since, &v); code != http.StatusOK {
		t.Fatalf("review = %d", code)
	}
	if len(v.Items) != 1 || v.Items[0].ID != "u3" || v.Items[0].Type != "account" || v.Items[0].Label != "trudy" ||
		v.Items[0].Creator.Label != "owner" || v.Items[0].State != "active" {
		t.Fatalf("items = %+v", v.Items)
	}
	if len(v.Changes) != 1 || v.Changes[0].Kind != "telegram.linked" {
		t.Fatalf("changes = %+v", v.Changes)
	}
	if code := get(t, h, "owner", "/api/audit/review", &v); code != http.StatusOK || len(v.Items) != 2 {
		t.Fatalf("default window = %d %+v", code, v.Items)
	}
	for target, want := range map[string]int{
		"/api/audit/review?since=yesterday":                                                     http.StatusBadRequest,
		"/api/audit/review?since=" + url.QueryEscape(t0.Add(48*time.Hour).Format(time.RFC3339)): http.StatusBadRequest,
	} {
		if code := get(t, h, "owner", target, nil); code != want {
			t.Errorf("%s = %d, want %d", target, code, want)
		}
	}
	if code := get(t, h, "alice", "/api/audit/review", nil); code != http.StatusForbidden {
		t.Errorf("non-Owner = %d", code)
	}
	if code := get(t, h, "", "/api/audit/review", nil); code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d", code)
	}
}

func TestReviewAPIRevokeOneAndAllWithStepUp(t *testing.T) {
	t.Parallel()
	h, acc := reviewSetup(t)
	one := map[string]any{"items": []map[string]string{{"type": "account", "id": "u2"}}}
	if w := post(t, h, "alice", "", "/api/audit/review/revoke", one); w.Code != http.StatusForbidden {
		t.Fatalf("non-Owner revoke = %d", w.Code)
	}
	w := post(t, h, "owner", "user_disable:u2", "/api/audit/review/revoke", one) // KIN-445: its own step-up
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte(`"status":"revoked"`)) || acc.active["u2"] {
		t.Fatalf("revoke one = %d %s", w.Code, w.Body)
	}
	all := map[string]any{"items": []map[string]string{{"type": "account", "id": "u2"}, {"type": "account", "id": "u3"}}}
	w = post(t, h, "owner", "", "/api/audit/review/revoke", all)
	if w.Code != http.StatusForbidden || !bytes.Contains(w.Body.Bytes(), []byte(`"scope":"review:revoke_all"`)) || !acc.active["u3"] {
		t.Fatalf("revoke all without step-up = %d %s", w.Code, w.Body)
	}
	w = post(t, h, "owner", "review:revoke_all", "/api/audit/review/revoke", all)
	if w.Code != http.StatusOK || acc.active["u3"] {
		t.Fatalf("revoke all = %d %s", w.Code, w.Body)
	}
	var res struct{ Results []httpapi.RevokeResultView }
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if len(res.Results) != 2 || res.Results[0].Status != "inactive" || res.Results[1].Status != "revoked" {
		t.Fatalf("results = %+v", res.Results)
	}
	for name, body := range map[string]any{
		"unknown type": map[string]any{"items": []map[string]string{{"type": "session", "id": "x"}}},
		"no items":     map[string]any{"items": []map[string]string{}},
	} {
		if w := post(t, h, "owner", "review:revoke_all", "/api/audit/review/revoke", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
}
