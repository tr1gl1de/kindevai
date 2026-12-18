package sqlite_test

import (
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// The task UI reads an attempt's applied events after a cursor, in order and in bounded pages (KIN-25); rejected
// events (from runners that did not hold the attempt) never show.
func TestAttemptLogPages(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	rec := func(runner string, fence, seq int64, kind, outcome string, body []byte) {
		t.Helper()
		if err := r.RecordEvent(ctx, domain.AttemptEvent{RunnerID: runner, Step: "s1", Fence: fence, AttemptSeq: seq,
			Kind: kind, Body: body, Outcome: outcome, RunnerAt: t0.Add(time.Duration(seq) * time.Second), ReceivedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	rec("r1", 1, 1, "execution.started", domain.OutcomeApplied, nil)
	for seq := int64(2); seq <= 50; seq++ {
		rec("r1", 1, seq, "execution.output", domain.OutcomeApplied, []byte(`{"stream":"stdout","offset":0,"data":"x"}`))
	}
	rec("r2", 1, 51, "execution.output", domain.OutcomeRejected, nil)
	rec("r1", 2, 1, "execution.started", domain.OutcomeApplied, nil)
	log := app.AttemptLog{Repo: r}
	page, err := log.Events(ctx, "s1", 1, 0, 1000)
	if err != nil || len(page) != app.MaxAttemptLogPage || page[0].Kind != "execution.started" || page[0].AttemptSeq != 1 ||
		!page[0].RunnerAt.Equal(t0.Add(time.Second)) {
		t.Fatalf("first page %d %+v %v", len(page), page[0], err)
	}
	rest, err := log.Events(ctx, "s1", 1, page[len(page)-1].AttemptSeq, 1000)
	if err != nil || len(rest) != 50-app.MaxAttemptLogPage || string(rest[0].Body) == "" || rest[len(rest)-1].AttemptSeq != 50 {
		t.Fatalf("rest %d %v", len(rest), err)
	}
	if none, _ := log.Events(ctx, "s1", 1, 50, 10); len(none) != 0 {
		t.Fatalf("after the end %+v", none)
	}
	if other, _ := log.Events(ctx, "s1", 2, 0, 10); len(other) != 1 {
		t.Fatalf("fence 2 %+v", other)
	}
}

// The task UI shows an attempt's latest workspace report of a kind (KIN-70): the newest applied event wins, rejected
// events and other attempts never show, and an attempt without one reports none.
func TestAttemptLogLatestOfKind(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	rec := func(runner string, fence, seq int64, kind, outcome, body string) {
		t.Helper()
		if err := r.RecordEvent(ctx, domain.AttemptEvent{RunnerID: runner, Step: "s1", Fence: fence, AttemptSeq: seq,
			Kind: kind, Body: []byte(body), Outcome: outcome, RunnerAt: t0.Add(time.Duration(seq) * time.Second), ReceivedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	rec("r1", 1, 1, "workspace.prepared", domain.OutcomeApplied, `{"branch":"a"}`)
	rec("r1", 1, 2, "workspace.changes", domain.OutcomeApplied, `{"headSha":"1"}`)
	rec("r1", 1, 3, "workspace.changes", domain.OutcomeApplied, `{"headSha":"2"}`)
	rec("r2", 1, 4, "workspace.changes", domain.OutcomeRejected, `{"headSha":"forged"}`)
	rec("r1", 2, 1, "workspace.changes", domain.OutcomeApplied, `{"headSha":"other"}`)
	log := app.AttemptLog{Repo: r}
	e, ok, err := log.Latest(ctx, "s1", 1, "workspace.changes")
	if err != nil || !ok || string(e.Body) != `{"headSha":"2"}` || e.AttemptSeq != 3 || !e.RunnerAt.Equal(t0.Add(3*time.Second)) {
		t.Fatalf("latest changes %+v %v %v", e, ok, err)
	}
	if e, ok, err := log.Latest(ctx, "s1", 1, "workspace.prepared"); err != nil || !ok || string(e.Body) != `{"branch":"a"}` {
		t.Fatalf("latest prepared %+v %v %v", e, ok, err)
	}
	if _, ok, err := log.Latest(ctx, "s1", 2, "workspace.prepared"); err != nil || ok {
		t.Fatalf("fence 2 prepared %v %v", ok, err)
	}
}

// KIN-419 review: the task chat reads the END of a long log (more than 4000 events), with its final failure.
func TestAttemptLogTailReadsTheNewestEvents(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	const n = 4200
	for seq := int64(1); seq <= n; seq++ {
		kind, body := "execution.output", []byte(`{"stream":"stdout","offset":0,"data":"line\n"}`)
		if seq == n {
			kind, body = "execution.failed", []byte(`{"reason":"tests failed"}`)
		}
		if err := r.RecordEvent(ctx, domain.AttemptEvent{RunnerID: "r1", Step: "s1", Fence: 1, AttemptSeq: seq, Kind: kind,
			Body: body, Outcome: domain.OutcomeApplied, RunnerAt: t0, ReceivedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RecordEvent(ctx, domain.AttemptEvent{RunnerID: "r2", Step: "s1", Fence: 1, AttemptSeq: n + 1, Kind: "execution.output",
		Outcome: domain.OutcomeRejected, RunnerAt: t0, ReceivedAt: t0}); err != nil {
		t.Fatal(err)
	}
	evs, err := app.AttemptLog{Repo: r}.Tail(ctx, "s1", 1, 300)
	if err != nil || len(evs) != 300 || evs[0].AttemptSeq != n-299 || evs[299].AttemptSeq != n || evs[299].Kind != "execution.failed" {
		t.Fatalf("tail %d %v", len(evs), err)
	}
}

// KIN-497: the chats read an attempt's newest tool calls and results: only applied execution.agent events of those
// kinds, in order, at most limit of them, masked again.
func TestAttemptLogToolsReadsTheNewestToolEvents(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	seq := int64(0)
	rec := func(step, kind, outcome string, body string) {
		t.Helper()
		seq++
		var b []byte
		if body != "" {
			b = []byte(body)
		}
		if err := r.RecordEvent(ctx, domain.AttemptEvent{RunnerID: "r1", Step: step, Fence: 1, AttemptSeq: seq, Kind: kind,
			Body: b, Outcome: outcome, RunnerAt: t0.Add(time.Duration(seq) * time.Second), ReceivedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	rec("s1", "execution.agent", domain.OutcomeApplied, `{"kind":"tool_use","id":"t0","tool":"Read"}`)
	for i := range 5 {
		rec("s1", "execution.output", domain.OutcomeApplied, `{"stream":"stdout","offset":0,"data":"x"}`)
		rec("s1", "execution.agent", domain.OutcomeApplied, `{"kind":"text","text":"hm"}`)
		rec("s1", "execution.agent", domain.OutcomeApplied, `{"kind":"tool_use","id":"t`+string(rune('1'+i))+`","tool":"Bash"}`)
		rec("s1", "execution.agent", domain.OutcomeApplied, `{"kind":"tool_result","id":"t`+string(rune('1'+i))+`","text":"token=ghp_Ab1Cd2Ef3Gh4Ij5Kl6Mn7"}`)
	}
	rec("s1", "execution.agent", domain.OutcomeRejected, `{"kind":"tool_use","id":"x","tool":"Bash"}`)
	rec("s2", "execution.agent", domain.OutcomeApplied, `{"kind":"tool_use","id":"y","tool":"Bash"}`)
	evs, err := app.AttemptLog{Repo: r}.Tools(ctx, "s1", 1, 4)
	if err != nil || len(evs) != 4 {
		t.Fatalf("tools %d %v", len(evs), err)
	}
	if !strings.Contains(string(evs[0].Body), `"id":"t4"`) || !strings.Contains(string(evs[3].Body), `"kind":"tool_result"`) || !strings.Contains(string(evs[3].Body), `"id":"t5"`) ||
		!evs[3].RunnerAt.After(evs[0].RunnerAt) {
		t.Fatalf("tools %s … %s", evs[0].Body, evs[3].Body)
	}
	if strings.Contains(string(evs[3].Body), "ghp_") {
		t.Fatalf("not masked: %s", evs[3].Body)
	}
}
