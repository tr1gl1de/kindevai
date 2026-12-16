package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// withBoard mounts the board API (KIN-376) on the intake env.
func (e *intakeEnv) withBoard(t *testing.T) *BoardHandler {
	t.Helper()
	bh := &BoardHandler{Boards: &app.Boards{Integrations: e.svc, Store: sqlite.New(e.db)}, StepUp: e.stepUp}
	mux := http.NewServeMux()
	bh.Register(mux)
	inner := e.h
	e.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			if p, ok := principals[r.Header.Get("X-Test-User")]; ok {
				r = r.WithContext(auth.WithPrincipal(r.Context(), p))
			}
			mux.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
	return bh
}

func (e *intakeEnv) stepUpRequired(t *testing.T, method, path string, body any, scope string) {
	t.Helper()
	w := e.do(t, "owner", method, path, body)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"scope":"`+scope+`"`) {
		t.Fatalf("%s %s without a step-up = %d %s, want step_up_required %s", method, path, w.Code, w.Body, scope)
	}
}

func (e *intakeEnv) ok(t *testing.T, method, path string, body any) {
	t.Helper()
	if w := e.do(t, "owner", method, path, body); w.Code != http.StatusOK && w.Code != http.StatusNoContent {
		t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body)
	}
}

// KIN-452 AC: the YouTrack settings that decide which issues start agents and with whose permissions need a step-up:
// linking a project (dangerous), the trigger tag, automatic planning and the state map (sensitive, autonomy family),
// linking or unlinking a YouTrack login (dangerous) and opening the board to members (dangerous). Without one nothing
// changes; with one it goes through. Unlinking a project, turning automatic planning off and closing the board never
// ask.
func TestYouTrackSettingsNeedStepUp(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	e.withBoard(t)
	e.refuse.Store(true)
	e.stepUpRequired(t, "PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "go-ai"}, TriggerScope("p1"))
	e.stepUpRequired(t, "PUT", "/api/projects/p1/integrations/youtrack/autoplan", AutoPlanRequest{AutoPlan: true}, AutoPlanScope("p1"))
	e.stepUpRequired(t, "PUT", "/api/projects/p1/integrations/youtrack/states",
		StatesRequest{States: map[string]string{"RUNNING": "In Progress"}}, StatesScope("p1"))
	e.stepUpRequired(t, "POST", "/api/integrations/youtrack/users", UserLinkRequest{Login: "owner", YouTrackLogin: "boss"}, UserLinkScope("owner1"))
	e.stepUpRequired(t, "PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "members"}, BoardAccessScope("p1"))
	e.stepUpRequired(t, "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: "KIN", BoardAccess: "members"},
		BoardAccessScope("p1"))
	b := e.view(t, "owner").Binding
	if b == nil || b.TriggerTag != "" && b.TriggerTag != "kindevai" || b.AutoPlan {
		t.Fatalf("binding changed without a step-up: %+v", b)
	}
	if links := decode[IntakeSettings](t, e.do(t, "owner", "GET", "/api/integrations/youtrack/intake", nil)).Links; len(links) != 0 {
		t.Fatalf("user linked without a step-up: %+v", links)
	}

	// Narrowing never asks.
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack/autoplan", AutoPlanRequest{AutoPlan: false})
	e.ok(t, "PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "owner"})
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: ""})
	e.stepUpRequired(t, "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: "KIN"}, YouTrackBindScope("p1"))
	if e.view(t, "owner").Binding != nil {
		t.Fatal("project linked without a step-up")
	}

	e.refuse.Store(false)
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: "KIN"})
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "go-ai"})
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack/autoplan", AutoPlanRequest{AutoPlan: true})
	e.ok(t, "PUT", "/api/projects/p1/integrations/youtrack/states", StatesRequest{States: map[string]string{"RUNNING": "In Progress"}})
	e.ok(t, "POST", "/api/integrations/youtrack/users", UserLinkRequest{Login: "owner", YouTrackLogin: "boss"})
	e.ok(t, "PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "members"})
	if b := e.view(t, "owner").Binding; b == nil || b.TriggerTag != "go-ai" || !b.AutoPlan {
		t.Fatalf("binding after the step-ups: %+v", b)
	}
	e.refuse.Store(true)
	e.stepUpRequired(t, "DELETE", "/api/integrations/youtrack/users/owner1", nil, UserUnlinkScope("owner1"))
	e.refuse.Store(false)
	e.ok(t, "DELETE", "/api/integrations/youtrack/users/owner1", nil)
}

// KIN-452: a member, an invalid value, an unknown account or an unbound project is refused before any step-up, and an
// unchanged trigger tag needs none.
func TestRefusedYouTrackSettingsNeverAskForStepUp(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	e.withBoard(t)
	e.refuse.Store(true)
	for _, c := range []struct {
		user, method, path string
		body               any
		code               int
	}{
		{"bob", "PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "x"}, http.StatusForbidden},
		{"owner", "PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "a}b"}, http.StatusUnprocessableEntity},
		{"owner", "PUT", "/api/projects/p2/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "x"}, http.StatusConflict},
		{"owner", "PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: ""}, http.StatusOK},
		{"bob", "PUT", "/api/projects/p1/integrations/youtrack/autoplan", AutoPlanRequest{AutoPlan: true}, 0},
		{"owner", "PUT", "/api/projects/p1/integrations/youtrack/states", StatesRequest{States: map[string]string{"WEATHER": "x"}}, http.StatusUnprocessableEntity},
		{"bob", "POST", "/api/integrations/youtrack/users", UserLinkRequest{Login: "owner", YouTrackLogin: "boss"}, http.StatusForbidden},
		{"owner", "POST", "/api/integrations/youtrack/users", UserLinkRequest{Login: "nobody", YouTrackLogin: "boss"}, http.StatusUnprocessableEntity},
		{"bob", "DELETE", "/api/integrations/youtrack/users/owner1", nil, http.StatusForbidden},
		{"bob", "PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "members"}, http.StatusForbidden},
		{"owner", "PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "all"}, http.StatusUnprocessableEntity},
		{"bob", "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: "KIN"}, http.StatusForbidden},
		{"owner", "PUT", "/api/projects/p1/integrations/youtrack", ShortNameRequest{ShortName: "no such!"}, http.StatusUnprocessableEntity},
	} {
		before := e.asked.Load()
		w := e.do(t, c.user, c.method, c.path, c.body)
		if (c.code != 0 && w.Code != c.code) || (c.code == 0 && w.Code < 400) || strings.Contains(w.Body.String(), "step_up") ||
			e.asked.Load() != before {
			t.Errorf("%s %s by %s = %d %s, want %d without a step-up", c.method, c.path, c.user, w.Code, w.Body, c.code)
		}
	}
}

// KIN-452: without a step-up service every guarded YouTrack setting is refused (fail closed).
func TestYouTrackSettingsFailClosed(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	bh := e.withBoard(t)
	e.handler.StepUp, e.intakeHandler.StepUp, bh.StepUp = nil, nil, nil
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/projects/p1/integrations/youtrack/trigger", TriggerTagRequest{TriggerTag: "go-ai"}},
		{"PUT", "/api/projects/p1/integrations/youtrack/autoplan", AutoPlanRequest{AutoPlan: true}},
		{"PUT", "/api/projects/p1/integrations/youtrack/states", StatesRequest{States: map[string]string{"RUNNING": "In Progress"}}},
		{"POST", "/api/integrations/youtrack/users", UserLinkRequest{Login: "owner", YouTrackLogin: "boss"}},
		{"DELETE", "/api/integrations/youtrack/users/owner1", nil},
		{"PUT", "/api/projects/p1/youtrack/board/access", BoardAccessRequest{Access: "members"}},
	} {
		if w := e.do(t, "owner", c.method, c.path, c.body); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
			t.Errorf("%s %s without a step-up service = %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}
