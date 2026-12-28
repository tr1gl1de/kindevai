package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KIN-706: long downloads are bounded by person and in all, and keep nobody from the calls.
func TestDownloadsAreLimitedApartFromCalls(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}, 16), make(chan struct{})
	mux := http.NewServeMux()
	httpapi.New(httpapi.Handler{
		Operations: &app.Service{Panel: fakePanel{}, Audit: nopAudit{}, Extensions: []app.Extension{{
			Operation: app.Operation{Name: "read_file", InputSchema: json.RawMessage(
				`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`)},
			ProjectOf: func(context.Context, json.RawMessage) (string, error) { return "p1", nil },
			Do: func(context.Context, app.Subject, json.RawMessage, *app.Call) (any, error) {
				return nil, app.ErrNotFound
			}}}},
		Files: &httpapi.Files{Operation: "read_file", Open: func(context.Context, app.Subject, string, *app.Call) (http.Handler, error) {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				started <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}), nil
		}},
		// The token is "<person>-<token>"; a run's subject is offered its own tools only.
		Authenticate: func(_ context.Context, v string) (app.Subject, error) {
			person, _, _ := strings.Cut(v, "-")
			s := app.Subject{Principal: auth.Principal{UserID: person}, AllProjects: true, Origin: app.Origin{Ref: v}}
			if person == "run" {
				s.Only = func(name string) bool { return name == "get_task" }
			}
			return s, nil
		}}, time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	send := func(method, path, token, body string) int {
		r, _ := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		res, err := srv.Client().Do(r)
		if err != nil {
			return 0
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	done := make(chan int, 8)
	download := func(token string) {
		go func() { done <- send("GET", "/mcp/artifacts/f1", token, "") }()
		<-started
	}
	if code := send("GET", "/mcp/artifacts/f1", "run-1", ""); code != http.StatusNotFound {
		t.Errorf("a run's token = %d", code)
	}
	download("ann-1")
	download("ann-2")
	if code := send("GET", "/mcp/artifacts/f1", "ann-3", ""); code != http.StatusTooManyRequests {
		t.Errorf("a person's third download = %d", code)
	}
	download("bob-1")
	download("bob-1")
	if code := send("GET", "/mcp/artifacts/f1", "eve-1", ""); code != http.StatusServiceUnavailable {
		t.Errorf("the fifth download = %d", code)
	}
	for _, token := range []string{"bob-1", "eve-1"} {
		if code := send("POST", "/mcp", token, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); code != http.StatusOK {
			t.Errorf("a call of %s during downloads = %d", token, code)
		}
	}
	close(release)
	for range 4 {
		if code := <-done; code != http.StatusOK {
			t.Errorf("a download = %d", code)
		}
	}
	if code := send("GET", "/mcp/artifacts/f1", "ann-3", ""); code != http.StatusOK {
		t.Errorf("after the others ended = %d", code)
	}
}
