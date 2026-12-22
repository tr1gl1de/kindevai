package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/insights/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/insights/app"
	"github.com/tr1gl1de/kindevai/internal/insights/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

var now = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

type projects struct{}

func (projects) Visible(_ context.Context, p auth.Principal) ([]string, error) {
	if p.Owner {
		return []string{"p1"}, nil
	}
	return nil, nil
}

type delivery struct{}

func (delivery) Facts(context.Context, []string, time.Time) (domain.Facts, error) {
	return domain.Facts{
		Completed: []time.Time{now.Add(-time.Hour)},
		Merges: []domain.Merge{{TaskID: "t1", TaskTitle: "Add login", ProjectID: "p1", URL: "https://gh/pr/7", Number: 7,
			Repository: "acme/web", TaskCreatedAt: now.Add(-90 * time.Minute), MergedAt: now.Add(-30 * time.Minute)}},
		Work: []domain.Work{{At: now.Add(-time.Hour), Duration: 2 * time.Hour}},
	}, nil
}
func (delivery) TasksByState(context.Context, []string) (map[string]int, error) {
	return map[string]int{"RUNNING": 1}, nil
}
func (delivery) Failures(context.Context, []string, time.Time, int) ([]domain.Activity, error) {
	return nil, nil
}

func (delivery) Ended(_ context.Context, _ []string, state string, _ time.Time, _ int) ([]domain.EndedTask, error) {
	if state != "FAILED" {
		return nil, nil
	}
	return []domain.EndedTask{{TaskID: "t3", TaskTitle: "Fix VAT export", At: now.Add(-time.Minute)}}, nil
}

type approvals struct{}

func (approvals) Waiting(context.Context, []string) (int, error) { return 1, nil }
func (approvals) Recent(context.Context, []string, time.Time, int) ([]domain.Activity, error) {
	return nil, nil
}

type alerts struct{}

func (alerts) CountActive(context.Context, []string, bool) (int, error) { return 3, nil }

type runners struct{}

func (runners) Counts(context.Context) (app.RunnerCounts, error) {
	return app.RunnerCounts{Online: 1, Total: 2}, nil
}

func handler() http.Handler {
	svc := &app.Service{Projects: projects{}, Delivery: delivery{}, Approvals: approvals{}, Alerts: alerts{},
		Runners: runners{}, Now: func() time.Time { return now }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-Test-User") {
		case "owner":
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: "o", Login: "owner", Owner: true}))
		case "member":
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: "m", Login: "member"}))
		}
		mux.ServeHTTP(w, r)
	})
}

func get(t *testing.T, user, path string) (int, []byte) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-Test-User", user)
	w := httptest.NewRecorder()
	handler().ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func TestOverviewAPI(t *testing.T) {
	t.Parallel()
	code, body := get(t, "owner", "/api/overview?period=30d")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var v httpapi.OverviewView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if v.Period != "30d" || v.Projects != 1 || len(v.AgentSecondsByDay) != 30 {
		t.Errorf("period %q projects %d days %d", v.Period, v.Projects, len(v.AgentSecondsByDay))
	}
	if v.TasksCompleted.Current != 1 || v.PRsMerged.Current != 1 || v.AgentSeconds.Current != 7200 {
		t.Errorf("kpis %+v %+v %+v", v.TasksCompleted, v.PRsMerged, v.AgentSeconds)
	}
	if v.LeadTimeSeconds.Current == nil || *v.LeadTimeSeconds.Current != 3600 || v.LeadTimeSeconds.Previous != nil {
		t.Errorf("lead time %+v", v.LeadTimeSeconds)
	}
	if v.Runners == nil || *v.Runners != (httpapi.RunnersView{Online: 1, Total: 2}) || v.OpenAlerts != 3 || v.ApprovalsWaiting != 1 {
		t.Errorf("runners %+v alerts %d approvals %d", v.Runners, v.OpenAlerts, v.ApprovalsWaiting)
	}
	if last := v.AgentSecondsByDay[29]; last.Day != "2026-12-07" || last.Seconds != 7200 {
		t.Errorf("last day %+v", last)
	}
	if len(v.Activity) != 1 || v.Activity[0].Kind != "pr_merged" || v.Activity[0].URL != "https://gh/pr/7" {
		t.Errorf("activity %+v", v.Activity)
	}
}

func TestOverviewAPIForAMemberWithoutProjects(t *testing.T) {
	t.Parallel()
	code, body := get(t, "member", "/api/overview")
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, body)
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["period"] != "7d" || raw["runners"] != nil || raw["projects"] != float64(0) {
		t.Errorf("body %s", body)
	}
	for _, k := range []string{"tasksByState", "activity", "agentSecondsByDay"} {
		if _, ok := raw[k].([]any); !ok {
			t.Errorf("%s = %v, want an array", k, raw[k])
		}
	}
}

func TestOverviewAPIRejectsAnUnknownPeriodAndAnonymousCalls(t *testing.T) {
	t.Parallel()
	if code, body := get(t, "owner", "/api/overview?period=1y"); code != http.StatusUnprocessableEntity {
		t.Errorf("unknown period: status %d: %s", code, body)
	}
	if code, _ := get(t, "", "/api/overview"); code != http.StatusUnauthorized {
		t.Errorf("anonymous: status %d", code)
	}
}

func TestNewsAPI(t *testing.T) {
	t.Parallel()
	code, body := get(t, "owner", "/api/overview/news?since=2026-12-07T14:00:00Z")
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	var v httpapi.NewsView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	if !v.Now.Equal(now) || v.Since == nil || len(v.Failed.Tasks) != 1 || v.Failed.Tasks[0].TaskID != "t3" || v.Finished.Tasks == nil {
		t.Fatalf("%s", body)
	}
	if code, body := get(t, "owner", "/api/overview/news"); code != http.StatusOK || !strings.Contains(string(body), `"since":null`) {
		t.Fatalf("first visit: %d %s", code, body)
	}
}

func TestNewsAPIRejectsABadMomentAndAnonymousCalls(t *testing.T) {
	t.Parallel()
	if code, body := get(t, "owner", "/api/overview/news?since=yesterday"); code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s", code, body)
	}
	if code, _ := get(t, "", "/api/overview/news"); code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", code)
	}
}
