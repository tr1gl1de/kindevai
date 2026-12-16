package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/maintenance/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

type gate struct {
	mu     sync.Mutex
	refuse bool
	asked  []string
}

func (g *gate) stepUp(scope func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sc := scope(r)
		g.mu.Lock()
		g.asked = append(g.asked, sc)
		refuse := g.refuse
		g.mu.Unlock()
		if refuse {
			httpx.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "step_up_required", "scope": sc})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *gate) set(refuse bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refuse, g.asked = refuse, nil
}

func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.asked)
}

func enabled(t *testing.T, h http.Handler, p *auth.Principal) bool {
	t.Helper()
	var v httpapi.StatusView
	if err := json.Unmarshal(do(t, h, p, "GET", "/api/maintenance", "").Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.Enabled
}

// KIN-452 AC: switching maintenance mode on (a brake) or changing its reason never asks; lifting it is a loosening and
// needs a dangerous step-up (maintenance:off) — without one the mode stays on, with one it is lifted. A member is
// refused before any prompt.
func TestLiftingMaintenanceNeedsStepUp(t *testing.T) {
	t.Parallel()
	g := &gate{}
	h := newServerGate(t, g.stepUp)
	owner := &auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	dev := &auth.Principal{UserID: "u2", Login: "dev"}
	g.set(true)
	if w := do(t, h, owner, "PUT", "/api/maintenance", `{"enabled":false}`); w.Code != http.StatusOK {
		t.Fatalf("off while off = %d %s", w.Code, w.Body)
	}
	for _, body := range []string{`{"enabled":true,"reason":"incident"}`, `{"enabled":true,"reason":"still the incident"}`} {
		if w := do(t, h, owner, "PUT", "/api/maintenance", body); w.Code != http.StatusOK {
			t.Fatalf("on = %d %s", w.Code, w.Body)
		}
	}
	if g.count() != 0 {
		t.Fatal("switching maintenance on asked for a step-up")
	}
	if w := do(t, h, dev, "PUT", "/api/maintenance", `{"enabled":false}`); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "step_up") || g.count() != 0 {
		t.Fatalf("member lifting = %d %s (asked %d)", w.Code, w.Body, g.count())
	}
	w := do(t, h, owner, "PUT", "/api/maintenance", `{"enabled":false}`)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"scope":"maintenance:off"`) {
		t.Fatalf("lifting without a step-up = %d %s", w.Code, w.Body)
	}
	if !enabled(t, h, owner) {
		t.Fatal("maintenance lifted without a step-up")
	}
	g.set(false)
	if w := do(t, h, owner, "PUT", "/api/maintenance", `{"enabled":false}`); w.Code != http.StatusOK {
		t.Fatalf("lifting with a step-up = %d %s", w.Code, w.Body)
	}
	if enabled(t, h, owner) {
		t.Fatal("maintenance still on after the step-up")
	}
}

// KIN-452: without a step-up service maintenance can still be switched on, never lifted (fail closed).
func TestLiftingMaintenanceFailsClosed(t *testing.T) {
	t.Parallel()
	h := newServerGate(t, nil)
	owner := &auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	if w := do(t, h, owner, "PUT", "/api/maintenance", `{"enabled":true}`); w.Code != http.StatusOK {
		t.Fatalf("on = %d", w.Code)
	}
	if w := do(t, h, owner, "PUT", "/api/maintenance", `{"enabled":false}`); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
		t.Fatalf("lifting without a step-up service = %d %s", w.Code, w.Body)
	}
}
