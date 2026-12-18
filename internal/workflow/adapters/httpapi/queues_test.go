package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

// The wire model of GET /api/agent-queues. The golden file is also read by web/src/api/queues.contract.test.ts,
// which checks it against the TypeScript types: change queues.go, the golden (go test -update), types.ts and that
// test together.
func TestAgentQueuesGolden(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	started := at.Add(-2 * time.Minute)
	running := app.QueueItem{ID: "s1", Kind: app.QueueItemStep, TaskID: "t1", TaskTitle: "Login page", ProjectID: "p1",
		StepKey: "api", StepTitle: "API", Phase: "implement", Agent: "codex", Status: app.QueueRunning, RunnerID: "r1",
		Since: started, StartedAt: &started, Elapsed: 2 * time.Minute,
		ETA: &app.ETA{FinishIn: 3 * time.Minute, Median: 5 * time.Minute, Samples: 12}}
	waiting := app.QueueItem{ID: "t2/web", Kind: app.QueueItemTask, TaskID: "t2", TaskTitle: "Docs", ProjectID: "p1",
		Issue: domain.LocalRef("WEB-7"), Priority: trackerdomain.PriorityHigh,
		StepKey: "web", StepTitle: "UI", Phase: "implement", Agent: "codex", Status: app.QueueWaiting, Position: 1,
		EligibleRunners: []string{"r1"}, Wait: app.WaitRunnersBusy, WaitDetail: "every runner is at its limit", Since: at,
		ETA: &app.ETA{StartIn: 5 * time.Minute, FinishIn: 10 * time.Minute, Median: 5 * time.Minute, Samples: 12}}
	held := app.QueueItem{ID: "t3", Kind: app.QueueItemHeld, TaskID: "t3", TaskTitle: "Billing", ProjectID: "p1",
		Status: app.QueueWaiting, Wait: app.WaitForApproval, Since: at}
	v := agentQueuesView(app.AgentQueues{GeneratedAt: at, Runners: []app.RunnerQueue{{
		Runner: app.QueueRunner{ID: "r1", Name: "build-box", Availability: app.RunnerOnline, MaxParallel: 1}, Busy: 1,
		Running: []app.QueueItem{running}, Queued: []app.QueueItem{waiting}}},
		Agents:  []app.AgentQueue{{Agent: "codex", Running: []app.QueueItem{running}, Queued: []app.QueueItem{waiting}}},
		Running: []app.QueueItem{running}, Queue: []app.QueueItem{waiting, held}})
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "agent_queues.golden.json")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("wire model changed (go test -update):\n%s", got)
	}
}

type queuesRepo struct{ err error }

func (q queuesRepo) QueueState(context.Context) (app.QueueState, error) {
	return app.QueueState{}, q.err
}
func (queuesRepo) WorkSamples(context.Context, int, time.Time) (map[app.QueueKey][]time.Duration, error) {
	return nil, nil
}

type queuesDir struct{}

func (queuesDir) QueueRunners(context.Context) ([]app.QueueRunner, error) { return nil, nil }

type queuesAccess struct{}

func (queuesAccess) Visible(context.Context, auth.Principal) (map[string]string, error) {
	return map[string]string{}, nil
}

type nothingHeld struct{ app.Repository }

func (nothingHeld) HeldSteps(context.Context) (map[string]int, error)    { return nil, nil }
func (nothingHeld) PausedTasks(context.Context) (map[string]bool, error) { return nil, nil }
func (nothingHeld) RecentFailures(context.Context, time.Time) (map[string]int, error) {
	return nil, nil
}

func TestAgentQueuesEndpoint(t *testing.T) {
	t.Parallel()
	svc := &app.Service{Repo: nothingHeld{}, Access: queuesAccess{}, Now: func() time.Time { return time.Unix(0, 0) }}
	h := &QueuesHandler{Queues: &app.Queues{Service: svc, Repo: queuesRepo{}, Runners: queuesDir{}}}
	mux := http.NewServeMux()
	h.Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/agent-queues", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/agent-queues", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "u1"}))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var v AgentQueuesView
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.Queue == nil || v.Runners == nil ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("member: %d %s", rec.Code, rec.Body)
	}

	h.Queues.Repo = queuesRepo{err: errors.New("disk on fire /secret/path")}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || bytes.Contains(rec.Body.Bytes(), []byte("secret")) {
		t.Fatalf("failure: %d %s", rec.Code, rec.Body)
	}
}

func (queuesAccess) Starter(context.Context, string, string) (app.Starter, error) {
	return app.Starter{}, nil
}
