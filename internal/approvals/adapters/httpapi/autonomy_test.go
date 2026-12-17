package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

type facts struct{}

func (facts) Repositories(context.Context, string) ([]app.RepositoryFact, error) {
	public := true
	return []app.RepositoryFact{{Name: "api", Public: &public}}, nil
}
func (facts) ExternalTracker(context.Context, string) (bool, error) { return false, nil }

// autonomyStack is the API with a step-up that grants the scopes in grants, each once.
func autonomyStack(t *testing.T) (stack, map[string]bool) {
	t.Helper()
	s := newStack(t)
	s.apv.Autonomy, s.apv.Facts = approvalsdb.New(s.d), facts{}
	grants := map[string]bool{}
	s.api.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !grants[scope(r)] {
				httpx.WriteError(w, http.StatusForbidden, "step_up_required", scope(r))
				return
			}
			delete(grants, scope(r))
			next.ServeHTTP(w, r)
		})
	}
	return s, grants
}

func TestLooseningNeedsAStepUpAndTheWarning(t *testing.T) {
	t.Parallel()
	s, grants := autonomyStack(t)
	const path = "/api/projects/p1/autonomy"
	body := map[string]any{"project": map[string]any{"start": true, "merge": true}}
	expect := func(user, method, path string, body any, code int, errCode string) map[string]any {
		t.Helper()
		w, out := s.do(t, user, method, path, body)
		if w.Code != code || errCode != "" && out["error"] != errCode {
			t.Fatalf("%s %s %s = %d %v, want %d %s", user, method, path, w.Code, out, code, errCode)
		}
		return out
	}
	for user, code := range map[string]int{"owner": 200, "alice": 200, "bob": 403, "carol": 404} {
		expect(user, http.MethodGet, path, nil, code, "")
	}
	for user, code := range map[string]int{"alice": 403, "bob": 403, "carol": 403} {
		grants["autonomy:p1"] = true // even with a confirmation of their own
		expect(user, http.MethodPut, path, body, code, "forbidden")
		expect(user, http.MethodPut, path+"/pause", map[string]any{"paused": false}, code, "forbidden")
	}
	expect("owner", http.MethodPut, path, body, 409, "warnings_unconfirmed")
	if !grants["autonomy:p1"] {
		t.Error("a refused request used up the confirmation")
	}
	body["acknowledged"] = []string{"public_repository"}
	delete(grants, "autonomy:p1")
	grants["autonomy:p2"] = true // a confirmation for another project
	expect("owner", http.MethodPut, path, body, 403, "step_up_required")
	if out := expect("owner", http.MethodGet, path, nil, 200, ""); out["project"].(map[string]any)["preset"] != "ask" {
		t.Fatalf("changed without a confirmation: %v", out)
	}
	grants["autonomy:p1"] = true
	out := expect("owner", http.MethodPut, path, body, 200, "")
	if p := out["project"].(map[string]any); p["preset"] != "dev" || p["setBy"] != "owner" || p["setAt"] == nil {
		t.Fatalf("%v", out)
	}
	// The pause works at once; ending it is confirmed.
	if out := expect("owner", http.MethodPut, path+"/pause", map[string]any{"paused": true}, 200, ""); out["pause"] == nil {
		t.Fatalf("%v", out)
	}
	expect("owner", http.MethodPut, path+"/pause", map[string]any{"paused": false}, 403, "step_up_required")
	// So does a task's "ask me".
	task, err := s.wf.CreateTask(t.Context(), "p1", `autonomy: dev {"askMe":false}`, "", "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	tp := "/api/tasks/" + task.ID + "/autonomy"
	expect("bob", http.MethodGet, tp, nil, 200, "")
	expect("carol", http.MethodGet, tp, nil, 404, "")
	expect("bob", http.MethodPut, tp, map[string]any{"askMe": true}, 403, "forbidden")
	if out := expect("owner", http.MethodPut, tp, map[string]any{"askMe": true}, 200, ""); out["askMe"] == nil {
		t.Fatalf("%v", out)
	}
	expect("owner", http.MethodPut, tp, map[string]any{"askMe": false}, 403, "step_up_required")
	grants["autonomy_task:"+task.ID] = true
	expect("owner", http.MethodPut, tp, map[string]any{"askMe": false}, 200, "")
}

func TestLooseningIsRefusedWithoutAStepUpService(t *testing.T) {
	t.Parallel()
	s, _ := autonomyStack(t)
	s.api.StepUp = nil
	w, _ := s.do(t, "owner", http.MethodPut, "/api/projects/p1/autonomy", map[string]any{
		"project": map[string]any{"start": true}, "acknowledged": []string{"public_repository"}})
	if w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// KIN-436: a page loaded before the update still saves: it sends the deprecated mergeWithoutCi, which stands for
// requireCi = !mergeWithoutCi when requireCi itself is left out; requireCi wins when both are sent.
func TestAutonomyAcceptsTheDeprecatedMergeWithoutCi(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		project map[string]any
		want    bool
	}{
		"stale tab, no CI merges off": {map[string]any{"mergeWithoutCi": false}, true},
		"stale tab, no CI merges on":  {map[string]any{"mergeWithoutCi": true}, false},
		"current page":                {map[string]any{"requireCi": true}, true},
		"requireCi wins":              {map[string]any{"requireCi": false, "mergeWithoutCi": false}, false},
		"neither: CI is not required": {map[string]any{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, grants := autonomyStack(t)
			grants["autonomy:p1"] = true
			w, out := s.do(t, "owner", http.MethodPut, "/api/projects/p1/autonomy", map[string]any{"project": c.project,
				"acknowledged": []string{"public_repository"}})
			if w.Code != http.StatusOK {
				t.Fatalf("%d %v", w.Code, out)
			}
			if got := out["project"].(map[string]any)["requireCi"]; got != c.want {
				t.Fatalf("requireCi %v, want %v", got, c.want)
			}
		})
	}
}

// Acceptance (KIN-479): the CLI permission bypass is off by default and switched on by the Owner only, with a fresh
// step-up and the warnings confirmed; it is stored for the project and a repository and read back.
func TestBypassSwitchNeedsTheOwnersStepUpAndIsStored(t *testing.T) {
	t.Parallel()
	s, grants := autonomyStack(t)
	const path = "/api/projects/p1/autonomy"
	_, out := s.do(t, "owner", http.MethodGet, path, nil)
	if out["project"].(map[string]any)["bypassPermissions"] != false {
		t.Fatalf("default %v", out)
	}
	body := map[string]any{"project": map[string]any{"bypassPermissions": true},
		"repositories": map[string]any{"api": map[string]any{"start": true, "bypassPermissions": true}}}
	if w, out := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusConflict {
		t.Fatalf("unconfirmed warnings: %d %v", w.Code, out)
	}
	body["acknowledged"] = []string{"public_repository"}
	if w, out := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusConflict {
		t.Fatalf("the bypass warning unconfirmed: %d %v", w.Code, out) // KIN-479 review: its own warning
	}
	body["acknowledged"] = []string{"public_repository", "cli_permission_bypass"}
	if w, _ := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusForbidden {
		t.Fatalf("without a step-up: %d", w.Code)
	}
	grants["autonomy:p1"] = true
	if w, _ := s.do(t, "alice", http.MethodPut, path, body); w.Code != http.StatusForbidden {
		t.Fatalf("a project admin: %d", w.Code)
	}
	grants["autonomy:p1"] = true
	w, out := s.do(t, "owner", http.MethodPut, path, body)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %v", w.Code, out)
	}
	_, out = s.do(t, "owner", http.MethodGet, path, nil)
	p := out["project"].(map[string]any)
	r := out["repositories"].([]any)[0].(map[string]any)
	if p["bypassPermissions"] != true || p["preset"] != "ask" || r["own"].(map[string]any)["bypassPermissions"] != true ||
		r["inForce"].(map[string]any)["bypassPermissions"] != true {
		t.Fatalf("stored %v", out)
	}
}

type privateFacts struct{}

func (privateFacts) Repositories(context.Context, string) ([]app.RepositoryFact, error) {
	private := false
	return []app.RepositoryFact{{Name: "api", Public: &private}}, nil
}
func (privateFacts) ExternalTracker(context.Context, string) (bool, error) { return false, nil }

// KIN-479 review: in a project that exposes nothing, switching the bypass on still needs its own warning confirmed.
func TestTheBypassWarningIsNeededWithoutOtherExposures(t *testing.T) {
	t.Parallel()
	s, grants := autonomyStack(t)
	s.apv.Facts = privateFacts{}
	const path = "/api/projects/p1/autonomy"
	if _, out := s.do(t, "owner", http.MethodGet, path, nil); len(out["exposures"].([]any)) != 0 {
		t.Fatalf("exposures %v", out["exposures"])
	}
	body := map[string]any{"project": map[string]any{"bypassPermissions": true}}
	grants["autonomy:p1"] = true
	if w, out := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusConflict || out["error"] != "warnings_unconfirmed" {
		t.Fatalf("%d %v", w.Code, out)
	}
	body["acknowledged"] = []string{"cli_permission_bypass"}
	if w, out := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusOK ||
		out["project"].(map[string]any)["bypassPermissions"] != true {
		t.Fatalf("%d %v", w.Code, out)
	}
}

// Acceptance (KIN-482): taking the agent's recommended option is off by default (the owner is asked), switched on by
// the Owner only with a fresh step-up, stored for the project and a repository and read back; a request without the
// field switches it off, never on.
func TestAutoDecideNeedsTheOwnersStepUpAndIsStored(t *testing.T) {
	t.Parallel()
	s, grants := autonomyStack(t)
	s.apv.Facts = privateFacts{}
	const path = "/api/projects/p1/autonomy"
	_, out := s.do(t, "owner", http.MethodGet, path, nil)
	if out["project"].(map[string]any)["autoDecide"] != false {
		t.Fatalf("default %v", out)
	}
	body := map[string]any{"project": map[string]any{"autoDecide": true},
		"repositories": map[string]any{"api": map[string]any{"autoDecide": true}}}
	if w, _ := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusForbidden {
		t.Fatalf("without a step-up: %d", w.Code)
	}
	grants["autonomy:p1"] = true
	if w, _ := s.do(t, "alice", http.MethodPut, path, body); w.Code != http.StatusForbidden {
		t.Fatalf("a project admin: %d", w.Code)
	}
	grants["autonomy:p1"] = true
	if w, out := s.do(t, "owner", http.MethodPut, path, body); w.Code != http.StatusOK {
		t.Fatalf("%d %v", w.Code, out)
	}
	_, out = s.do(t, "owner", http.MethodGet, path, nil)
	p := out["project"].(map[string]any)
	r := out["repositories"].([]any)[0].(map[string]any)
	if p["autoDecide"] != true || p["preset"] != "ask" || r["own"].(map[string]any)["autoDecide"] != true ||
		r["inForce"].(map[string]any)["autoDecide"] != true {
		t.Fatalf("stored %v", out)
	}
	grants["autonomy:p1"] = true
	if w, out := s.do(t, "owner", http.MethodPut, path, map[string]any{"project": map[string]any{}}); w.Code != http.StatusOK ||
		out["project"].(map[string]any)["autoDecide"] != false {
		t.Fatalf("left out: %d %v", w.Code, out)
	}
}

// KIN-511: the setting reads back as one of two levels; a legacy start+merge value is "custom".
func TestAutonomyReadsBackAsALevel(t *testing.T) {
	t.Parallel()
	s, grants := autonomyStack(t)
	const path = "/api/projects/p1/autonomy"
	level := func() string {
		t.Helper()
		w, out := s.do(t, "owner", http.MethodGet, path, nil)
		if w.Code != 200 {
			t.Fatalf("GET = %d %v", w.Code, out)
		}
		return out["project"].(map[string]any)["level"].(string)
	}
	if got := level(); got != "review" {
		t.Fatalf("default level = %s", got)
	}
	grants["autonomy:p1"] = true
	w, out := s.do(t, "owner", http.MethodPut, path, map[string]any{"project": map[string]any{"start": true, "merge": true, "releasePr": true}, "acknowledged": []string{"public_repository"}})
	if w.Code != 200 || out["project"].(map[string]any)["level"] != "full" {
		t.Fatalf("PUT full = %d %v", w.Code, out)
	}
	if got := level(); got != "full" {
		t.Fatalf("level after full = %s", got)
	}
}
