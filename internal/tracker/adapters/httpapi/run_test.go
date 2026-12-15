package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

type fakeRunner struct {
	err   error
	calls []string
}

func (f *fakeRunner) Run(_ context.Context, a projects.Actor, key string, force bool, seen string) (app.RunResult, error) {
	call := a.UserID + " " + key + map[bool]string{true: " force", false: ""}[force]
	if seen != "" {
		call += " seen=" + seen
	}
	f.calls = append(f.calls, call)
	return app.RunResult{TaskID: "t-9"}, f.err
}

func runRequest(t *testing.T, h *RunHandler, body string, signedIn bool) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	h.Register(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/issues/DEMO-3/run", strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if signedIn {
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "u1", Owner: true}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// KIN-242: POST /api/issues/{key}/run starts the card's task (body optional, force for the Owner's override).
func TestRunEndpoint(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{}
	rec := runRequest(t, &RunHandler{Runs: r}, "", true)
	var got RunIssueResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.TaskID != "t-9" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := runRequest(t, &RunHandler{Runs: r}, `{"force":true}`, true); rec.Code != http.StatusOK {
		t.Fatalf("force: %d", rec.Code)
	}
	if len(r.calls) != 2 || r.calls[0] != "u1 DEMO-3" || r.calls[1] != "u1 DEMO-3 force" {
		t.Fatalf("calls %v", r.calls)
	}
	// KIN-385: the card's run version the person saw goes to the run.
	if rec := runRequest(t, &RunHandler{Runs: r}, `{"version":"abc123"}`, true); rec.Code != http.StatusOK ||
		r.calls[len(r.calls)-1] != "u1 DEMO-3 seen=abc123" {
		t.Fatalf("version: %d %v", rec.Code, r.calls)
	}
	// A client that sends no body (chunked, unknown length) runs without force.
	mux := http.NewServeMux()
	(&RunHandler{Runs: r}).Register(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/issues/DEMO-3/run", http.NoBody)
	req.ContentLength = -1
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "u1"}))
	chunked := httptest.NewRecorder()
	if mux.ServeHTTP(chunked, req); chunked.Code != http.StatusOK || r.calls[len(r.calls)-1] != "u1 DEMO-3" {
		t.Fatalf("no body: %d %v", chunked.Code, r.calls)
	}
	if rec := runRequest(t, &RunHandler{Runs: r}, "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	if rec := runRequest(t, &RunHandler{Runs: r}, `{"force":true,"x":1}`, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", rec.Code)
	}
}

// KIN-242 AC: a repeated run of an active card is 409; the other refusals map to their status and code.
func TestRunEndpointErrors(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]struct {
		status int
		code   string
	}{
		domain.ErrNotFound:                          {404, "not_found"},
		app.ErrRunForbidden:                         {403, "forbidden"},
		&app.BlockedError{Keys: []string{"DEMO-2"}}: {409, "blocked_by_open_issue"},
		app.ErrRunActive:                            {409, "task_active"},
		app.ErrCardChanged:                          {409, "card_changed"},
		domain.ErrNotLocalTracker:                   {409, "not_local_tracker"},
		app.ErrAgentUnavailable:                     {503, "planner_unavailable"},
		errors.New("boom"):                          {500, "internal"},
	} {
		rec := runRequest(t, &RunHandler{Runs: &fakeRunner{err: err}}, "", true)
		var body struct{ Error, Message string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != want.status || body.Error != want.code {
			t.Errorf("%v -> %d %s, want %d %s", err, rec.Code, body.Error, want.status, want.code)
		}
		if want.code == "blocked_by_open_issue" && !strings.Contains(body.Message, "DEMO-2") {
			t.Errorf("blocked message %q", body.Message)
		}
	}
}
