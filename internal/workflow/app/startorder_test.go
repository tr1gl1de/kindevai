package app

import (
	"slices"
	"testing"
	"time"

	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-251: the start order is the card's priority, then first in first out; waiting PriorityAgeing longer makes up
// for one level, so nothing starves; work without a card is normal.
func TestStartOrder(t *testing.T) {
	t.Parallel()
	const (
		critical = trackerdomain.PriorityCritical
		high     = trackerdomain.PriorityHigh
		normal   = trackerdomain.PriorityNormal
		low      = trackerdomain.PriorityLow
	)
	entry := func(id string, p trackerdomain.Priority, queued time.Duration) StartEntry {
		return StartEntry{ID: id, Priority: p, Since: t0.Add(queued)}
	}
	for _, c := range []struct {
		name string
		in   []StartEntry
		want []string
	}{
		{"no cards: first in first out",
			[]StartEntry{entry("b", "", time.Minute), entry("a", "", 0), entry("c", "", time.Hour)}, []string{"a", "b", "c"}},
		{"equal priorities: first in first out, whatever the wait",
			[]StartEntry{entry("b", low, 1000*time.Hour), entry("a", low, 0), entry("c", low, 1001*time.Hour)}, []string{"a", "b", "c"}},
		{"queued at the same moment: the listed order",
			[]StartEntry{entry("a", high, 0), entry("b", high, 0), entry("c", high, 0)}, []string{"a", "b", "c"}},
		{"priority goes before arrival",
			[]StartEntry{entry("low", low, 0), entry("normal", normal, time.Minute), entry("high", high, 2*time.Minute),
				entry("critical", critical, 3*time.Minute)}, []string{"critical", "high", "normal", "low"}},
		{"without a card counts as normal",
			[]StartEntry{entry("low", low, 0), entry("youtrack", "", 2*time.Minute), entry("card", normal, 3*time.Minute),
				entry("first", normal, time.Minute), entry("high", high, 4*time.Minute)},
			[]string{"high", "first", "youtrack", "card", "low"}},
		{"just short of the ageing period the priority still wins",
			[]StartEntry{entry("normal", normal, 0), entry("high", high, PriorityAgeing)}, []string{"high", "normal"}},
		{"ageing: one period longer makes up for one level",
			[]StartEntry{entry("high", high, PriorityAgeing+time.Second), entry("normal", normal, 0)}, []string{"normal", "high"}},
		{"ageing: low goes before critical work queued three periods later",
			[]StartEntry{entry("new", critical, 3*PriorityAgeing+time.Second), entry("old", critical, 3*PriorityAgeing-time.Second),
				entry("low", low, 0)}, []string{"old", "low", "new"}},
		{"pinned go first, the earlier pin first, then the usual order",
			[]StartEntry{entry("crit", critical, 0), {ID: "p2", Priority: low, Since: t0.Add(time.Hour), Pinned: t0.Add(2 * time.Minute)},
				{ID: "p1", Priority: low, Since: t0.Add(2 * time.Hour), Pinned: t0.Add(time.Minute)}, entry("n", normal, 0)},
			[]string{"p1", "p2", "crit", "n"}},
		{"pinned with the same pin time: the usual order decides",
			[]StartEntry{{ID: "b", Since: t0.Add(time.Minute), Pinned: t0}, {ID: "a", Since: t0, Pinned: t0}}, []string{"a", "b"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, e := range startEntries(c.in) {
				got = append(got, e.ID)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("order %v, want %v", got, c.want)
			}
		})
	}
}

// Planning runs started from cards ("Run with agent") that had to queue go to a runner by priority; the order shown
// is the order assigned.
func TestQueuedPlanningRunsStartByPriority(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	e.plans.tasks = e.repo
	e.pool.set("p1") // no runner: the runs queue
	byRun := map[string]string{}
	q, repo := newQueues(e.schedEnv, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}})
	var tasks []string
	for i, p := range []trackerdomain.Priority{trackerdomain.PriorityLow, trackerdomain.PriorityNormal, trackerdomain.PriorityCritical, trackerdomain.PriorityNormal} {
		id := string(rune('a' + i))
		taskID, err := e.svc.StartForLocalIssue(t.Context(), LocalIssueRun{ProjectID: "p1", IssueID: id,
			IssueKey: "DEMO-" + string(rune('1'+i)), Title: "Card " + id, Principal: admin})
		if err != nil {
			t.Fatal(err)
		}
		e.repo.setPriority(taskID, p)
		run := e.run(t, taskID)
		byRun[run.StepID()] = taskID
		tasks = append(tasks, taskID)
		e.clock.Add(time.Second)
	}
	e.schedule(t)
	if as := e.disp.takeAssigned(); len(as) != 0 {
		t.Fatalf("assigned without a runner: %+v", as)
	}
	e.pool.set("p1", cliRunner("r1", "claude"))
	for _, id := range tasks {
		repo.planning = append(repo.planning, QueuedPlanning{Run: e.run(t, id), Task: e.task(t, id), Priority: e.repo.priorities[id]})
	}
	want := []string{tasks[2], tasks[1], tasks[3], tasks[0]}
	var shown, got []string
	for _, it := range snapshot(t, q).Queue {
		shown = append(shown, it.TaskID)
		// KIN-247: the item names its card and the priority that put it there.
		if it.Priority != e.repo.priorities[it.TaskID] || it.Issue.Provider != domain.IssueProviderLocal || it.Issue.Key == "" {
			t.Errorf("item %s: priority %q issue %+v", it.TaskID, it.Priority, it.Issue)
		}
	}
	e.schedule(t)
	for _, a := range e.disp.takeAssigned() {
		got = append(got, byRun[a.StepID])
	}
	if !slices.Equal(got, want) || !slices.Equal(shown, want) {
		t.Fatalf("assigned %v, shown %v, want %v", got, shown, want)
	}
}
