package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-329: turning it on needs the Owner and a fresh step-up for this very project; turning it off needs the Owner only.
func TestReadAccessAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/api/projects/p1/read-access"
	e.svc.ReadRunners = func(context.Context, string) ([]app.ReadAccessRunner, error) {
		return []app.ReadAccessRunner{{ID: "r1", Name: "box", Supported: true, Strict: true}, {ID: "r2", Name: "old"}}, nil
	}
	v := decode[ReadAccess](t, e.do(t, "owner", "GET", path, nil))
	if v.Enabled || v.SetAt != nil || len(v.Runners) != 2 || !v.Runners[0].Strict || v.Runners[1].Supported {
		t.Fatalf("default: %+v", v)
	}
	if w := e.do(t, "owner", "PUT", path, ReadAccessRequest{Enabled: true}); w.Code != http.StatusForbidden {
		t.Fatalf("no step-up service must refuse: %d", w.Code)
	}
	granted, asked := "", 0
	e.handler.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			if scope(r) != granted {
				httpx.WriteError(w, http.StatusForbidden, "step_up_required", "confirm")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	for _, g := range []string{"", "read_access:p2", "autonomy:p1"} {
		granted = g
		if w := e.do(t, "owner", "PUT", path, ReadAccessRequest{Enabled: true}); w.Code != http.StatusForbidden {
			t.Fatalf("grant %q: %d", g, w.Code)
		}
	}
	for _, m := range []string{"GET", "PUT"} {
		if w := e.do(t, "bob", m, path, ReadAccessRequest{Enabled: true}); w.Code != http.StatusForbidden {
			t.Fatalf("%s by a non-owner: %d", m, w.Code)
		}
	}
	if w := e.do(t, "", "GET", path, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if v := decode[ReadAccess](t, e.do(t, "owner", "GET", path, nil)); v.Enabled {
		t.Fatal("a refused request turned it on")
	}
	granted = ReadAccessScope("p1")
	if v := decode[ReadAccess](t, e.do(t, "owner", "PUT", path, ReadAccessRequest{Enabled: true})); !v.Enabled || v.SetBy != "owner" || v.SetAt == nil {
		t.Fatalf("on: %+v", v)
	}
	before := asked
	if v := decode[ReadAccess](t, e.do(t, "owner", "PUT", path, ReadAccessRequest{})); v.Enabled || asked != before {
		t.Fatalf("off must work at once, without a step-up: %+v, asked %d", v, asked-before)
	}
	if w := e.do(t, "owner", "GET", "/api/projects/nope/read-access", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", w.Code)
	}
}
