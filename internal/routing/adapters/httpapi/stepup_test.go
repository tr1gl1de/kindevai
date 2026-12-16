package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/routing/adapters/httpapi"
)

// gate is a fake step-up: it records every scope asked for and, while refuse is set, answers 403 step_up_required.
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

func (g *gate) scopes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked)
}

func settingsOf(t *testing.T, mux *http.ServeMux, who, path string) string {
	t.Helper()
	code, out := do(t, mux, who, "GET", path, "")
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d", path, code)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// KIN-452 AC: turning a CLI on again for every project (this is how an emergency stop is lifted: dangerous,
// agent_resume) and turning it on in a project or changing or resetting a role's binding (sensitive, autonomy family)
// need a step-up; without one nothing changes, with one it goes through. Turning a CLI off, the emergency stop and
// turning on a CLI that is already on never ask.
func TestAgentSettingsNeedStepUpWhenLoosening(t *testing.T) {
	t.Parallel()
	g := &gate{}
	mux, _, _ := serverGate(t, g)
	binding := `{"primary":{"agent":"codex","model":"gpt-5"},"fallback":[],"strategy":"ordered"}`

	g.set(true)
	if code, out := do(t, mux, "owner", "POST", "/api/agents/switches/codex/emergency-stop", ""); code != http.StatusOK {
		t.Fatalf("emergency stop = %d %v", code, out)
	}
	if code, _ := do(t, mux, "owner", "PUT", "/api/agents/switches/codex", `{"enabled":false}`); code != http.StatusNoContent {
		t.Fatalf("turning a CLI off = %d", code)
	}
	if code, _ := do(t, mux, "admin", "PUT", "/api/projects/p1/agents/switches/claude", `{"enabled":false}`); code != http.StatusNoContent {
		t.Fatalf("turning a CLI off in a project = %d", code)
	}
	if got := g.scopes(); len(got) != 0 {
		t.Fatalf("the emergency stop or turning off asked for a step-up: %v", got)
	}
	before, beforeP1 := settingsOf(t, mux, "owner", "/api/agents"), settingsOf(t, mux, "owner", "/api/projects/p1/agents")
	for _, c := range []struct{ who, method, path, body, scope string }{
		{"owner", "PUT", "/api/agents/switches/codex", `{"enabled":true}`, "agent_resume:codex"},
		{"admin", "PUT", "/api/projects/p1/agents/switches/claude", `{"enabled":true}`, "agent_switch:p1.claude"},
		{"owner", "PUT", "/api/agents/bindings/implementer", binding, "agent_binding:implementer"},
		{"owner", "DELETE", "/api/agents/bindings/implementer", "", "agent_binding:implementer"},
		{"admin", "PUT", "/api/projects/p1/agents/bindings/reviewer", binding, "agent_binding:p1.reviewer"},
		{"admin", "DELETE", "/api/projects/p1/agents/bindings/reviewer", "", "agent_binding:p1.reviewer"},
	} {
		code, out := do(t, mux, c.who, c.method, c.path, c.body)
		if code != http.StatusForbidden || out["error"] != "step_up_required" || out["scope"] != c.scope {
			t.Errorf("%s %s without a step-up = %d %v, want step_up_required %s", c.method, c.path, code, out, c.scope)
		}
	}
	if after := settingsOf(t, mux, "owner", "/api/agents"); after != before {
		t.Fatalf("settings changed without a step-up:\n%s\n%s", before, after)
	}
	if after := settingsOf(t, mux, "owner", "/api/projects/p1/agents"); after != beforeP1 {
		t.Fatalf("project settings changed without a step-up:\n%s\n%s", beforeP1, after)
	}

	g.set(false)
	for _, c := range [][4]string{
		{"owner", "PUT", "/api/agents/switches/codex", `{"enabled":true}`},
		{"admin", "PUT", "/api/projects/p1/agents/switches/claude", `{"enabled":true}`},
		{"owner", "PUT", "/api/agents/bindings/implementer", binding},
		{"owner", "DELETE", "/api/agents/bindings/implementer", ""},
		{"admin", "PUT", "/api/projects/p1/agents/bindings/reviewer", binding},
		{"admin", "DELETE", "/api/projects/p1/agents/bindings/reviewer", ""},
	} {
		if code, out := do(t, mux, c[0], c[1], c[2], c[3]); code != http.StatusNoContent {
			t.Errorf("%s %s with a step-up = %d %v", c[1], c[2], code, out)
		}
	}
	if s := settingsOf(t, mux, "owner", "/api/agents"); !strings.Contains(s, `{"agent":"codex","enabled":true,"set":true`) {
		t.Fatalf("codex not on again after the step-up: %s", s)
	}
	g.set(true)
	if code, out := do(t, mux, "owner", "PUT", "/api/agents/switches/claude", `{"enabled":true}`); code != http.StatusNoContent || len(g.scopes()) != 0 {
		t.Fatalf("turning on a CLI that is on = %d %v, asked %v", code, out, g.scopes())
	}
}

// KIN-452: the use case's own refusals come first, so they never ask for (or use up) a step-up.
func TestRefusedAgentChangesNeverAskForStepUp(t *testing.T) {
	t.Parallel()
	g := &gate{}
	mux, _, _ := serverGate(t, g)
	do(t, mux, "owner", "PUT", "/api/agents/switches/codex", `{"enabled":false}`)
	g.set(true)
	for _, c := range []struct {
		who, method, path, body string
		code                    int
	}{
		{"admin", "PUT", "/api/agents/switches/claude", `{"enabled":true}`, http.StatusForbidden},
		{"owner", "PUT", "/api/agents/switches/nope", `{"enabled":true}`, http.StatusUnprocessableEntity},
		{"owner", "PUT", "/api/agents/switches/claude", `{}`, http.StatusUnprocessableEntity},
		{"dev", "PUT", "/api/projects/p1/agents/switches/claude", `{"enabled":true}`, http.StatusForbidden},
		{"admin", "PUT", "/api/projects/p9/agents/switches/claude", `{"enabled":true}`, http.StatusNotFound},
		{"admin", "PUT", "/api/projects/p1/agents/switches/codex", `{"enabled":true}`, http.StatusConflict},
		{"admin", "PUT", "/api/agents/bindings/implementer", `{"primary":{"agent":"claude"}}`, http.StatusForbidden},
		{"owner", "PUT", "/api/agents/bindings/implementer", `{"primary":{"agent":"claude","model":"--x"}}`, http.StatusUnprocessableEntity},
		{"owner", "PUT", "/api/agents/bindings/nobody", `{"primary":{"agent":"claude"}}`, http.StatusUnprocessableEntity},
		{"admin", "DELETE", "/api/agents/bindings/implementer", "", http.StatusForbidden},
		{"owner", "DELETE", "/api/agents/bindings/nobody", "", http.StatusUnprocessableEntity},
		{"dev", "PUT", "/api/projects/p1/agents/bindings/reviewer", `{"primary":{"agent":"claude"}}`, http.StatusForbidden},
		{"dev", "DELETE", "/api/projects/p1/agents/bindings/reviewer", "", http.StatusForbidden},
	} {
		if code, out := do(t, mux, c.who, c.method, c.path, c.body); code != c.code {
			t.Errorf("%s %s by %s = %d %v, want %d", c.method, c.path, c.who, code, out, c.code)
		}
	}
	if got := g.scopes(); len(got) != 0 {
		t.Fatalf("refused requests asked for a step-up: %v", got)
	}
}

// KIN-452: without a step-up service the loosening changes are refused (fail closed); the brake still works.
func TestAgentStepUpFailsClosed(t *testing.T) {
	t.Parallel()
	mux, _, _ := serverGate(t, nil)
	if code, _ := do(t, mux, "owner", "POST", "/api/agents/switches/codex/emergency-stop", ""); code != http.StatusOK {
		t.Fatalf("emergency stop without a step-up service = %d", code)
	}
	for _, c := range [][4]string{
		{"owner", "PUT", "/api/agents/switches/codex", `{"enabled":true}`},
		{"owner", "PUT", "/api/agents/bindings/implementer", `{"primary":{"agent":"claude"}}`},
		{"admin", "DELETE", "/api/projects/p1/agents/bindings/reviewer", ""},
	} {
		if code, out := do(t, mux, c[0], c[1], c[2], c[3]); code != http.StatusForbidden || out["error"] != "step_up_required" {
			t.Errorf("%s %s without a step-up service = %d %v", c[1], c[2], code, out)
		}
	}
	if code, _ := do(t, mux, "owner", "POST", "/api/agents/switches/claude/emergency-stop", ""); code != http.StatusOK {
		t.Fatalf("emergency stop without a step-up service = %d", code)
	}
}

func TestAgentScopes(t *testing.T) {
	t.Parallel()
	for got, want := range map[string]string{
		httpapi.ResumeScope("claude"):           "agent_resume:claude",
		httpapi.SwitchScope("p1", "claude"):     "agent_switch:p1.claude",
		httpapi.BindingScope("", "reviewer"):    "agent_binding:reviewer",
		httpapi.BindingScope("p1", "reviewer"):  "agent_binding:p1.reviewer",
		httpapi.BindingScope("p.1", "reviewer"): "agent_binding:sha256-",
	} {
		if !strings.HasPrefix(got, want) {
			t.Errorf("scope %q, want %q", got, want)
		}
	}
}
