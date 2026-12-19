package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-538: raise and pin change the start order of queued work; nothing running is taken back.

func readyOrder(t *testing.T, e schedEnv) []string {
	t.Helper()
	q, err := e.repo.ReadyQueue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range startEntries(q) {
		ids = append(ids, x.ID)
	}
	return ids
}

func threeReady(t *testing.T) (schedEnv, *memAudit, [3]domain.Task) {
	e, a := newPauseEnv()
	var ts [3]domain.Task
	for i := range ts {
		ts[i] = e.task(t, onlyStep("git"))
		task := e.repo.tasks[ts[i].ID]
		task.CreatedAt = time.Date(2026, 1, 1, 0, i, 0, 0, time.UTC)
		e.repo.tasks[ts[i].ID] = task
	}
	return e, a, ts
}

func TestRaiseMovesTaskToFrontOfItsPriorityClass(t *testing.T) {
	t.Parallel()
	e, a, ts := threeReady(t)
	e.repo.setPriority(ts[0].ID, trackerdomain.PriorityHigh)
	if _, err := e.svc.RaiseTaskAs(t.Context(), owner, ts[2].ID); err != nil {
		t.Fatal(err)
	}
	// ts[1] and ts[2] are normal, ts[0] is high and arrived earlier: raising does not pass a higher class.
	if got, want := readyOrder(t, e), []string{ts[0].ID, ts[2].ID, ts[1].ID}; !slices.Equal(got, want) {
		t.Fatalf("order %v want %v", got, want)
	}
	if countKind(a, KindTaskRaised) != 1 {
		t.Fatalf("audit %v", countKind(a, KindTaskRaised))
	}
	// Raising the task that is already first changes nothing and is not audited.
	if _, err := e.svc.RaiseTaskAs(t.Context(), owner, ts[2].ID); err != nil || countKind(a, KindTaskRaised) != 1 {
		t.Fatalf("repeat raise: %v %v", err, countKind(a, KindTaskRaised))
	}
	// A later raise goes in front of the earlier one.
	if _, err := e.svc.RaiseTaskAs(t.Context(), owner, ts[1].ID); err != nil {
		t.Fatal(err)
	}
	if got, want := readyOrder(t, e), []string{ts[0].ID, ts[1].ID, ts[2].ID}; !slices.Equal(got, want) {
		t.Fatalf("order %v want %v", got, want)
	}
}

func TestPinStartsFirstAndUnpinRestoresOrder(t *testing.T) {
	t.Parallel()
	e, a, ts := threeReady(t)
	e.repo.setPriority(ts[0].ID, trackerdomain.PriorityCritical)
	for _, id := range []string{ts[2].ID, ts[1].ID, ts[2].ID} { // the repeat is a no-op
		if _, err := e.svc.PinTaskAs(t.Context(), owner, id); err != nil {
			t.Fatal(err)
		}
		e.svc.Now = func() time.Time { return time.Now().Add(time.Hour) }
	}
	if got, want := readyOrder(t, e), []string{ts[2].ID, ts[1].ID, ts[0].ID}; !slices.Equal(got, want) {
		t.Fatalf("pinned first, earlier pin first: %v want %v", got, want)
	}
	if n := countKind(a, KindTaskPinned); n != 2 {
		t.Fatalf("pin audit %d", n)
	}
	for _, id := range []string{ts[2].ID, ts[1].ID} {
		if d, err := e.svc.UnpinTaskAs(t.Context(), owner, id); err != nil || d.Pinned {
			t.Fatal(err, d.Pinned)
		}
	}
	if got, want := readyOrder(t, e), []string{ts[0].ID, ts[1].ID, ts[2].ID}; !slices.Equal(got, want) {
		t.Fatalf("after unpin %v want %v", got, want)
	}
	if n := countKind(a, KindTaskUnpinned); n != 2 {
		t.Fatalf("unpin audit %d", n)
	}
}

func TestPinnedTaskStartsBeforeOlderOnes(t *testing.T) {
	t.Parallel()
	e, _, ts := threeReady(t)
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	if _, err := e.svc.PinTaskAs(t.Context(), owner, ts[2].ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if got, _ := e.repo.Task(t.Context(), ts[2].ID); got.State != domain.TaskRunning {
		t.Fatalf("the pinned task did not start first: %s", got.State)
	}
}

func TestQueueOrderIsForManagersAndQueuedTasks(t *testing.T) {
	t.Parallel()
	e, _, ts := threeReady(t)
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "admin": {"p1": RoleProjectAdmin}, "member": {"p1": "starter"}}
	for name, f := range map[string]func() error{
		"raise": func() error { _, err := e.svc.RaiseTaskAs(t.Context(), member, ts[0].ID); return err },
		"pin":   func() error { _, err := e.svc.PinTaskAs(t.Context(), member, ts[0].ID); return err },
	} {
		if err := f(); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s by a member: %v", name, err)
		}
	}
	if _, err := e.svc.RaiseTaskAs(t.Context(), admin, ts[0].ID); err != nil {
		t.Fatalf("project admin raise: %v", err)
	}
	created, err := e.svc.CreateTask(t.Context(), "p1", "New", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PinTaskAs(t.Context(), owner, created.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("a CREATED task is not in the queue: %v", err)
	}
}

func TestRaisedRunningTaskDoesNotTakeBackRunningAttempt(t *testing.T) {
	t.Parallel()
	e, _, ts := threeReady(t)
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	e.schedule(t)
	if _, err := e.svc.RaiseTaskAs(t.Context(), owner, ts[2].ID); err != nil {
		t.Fatal(err)
	}
	got, ex := e.state(t, ts[0].ID)
	if got.State != domain.TaskRunning || ex.Steps[0].State != domain.StepClaimed {
		t.Fatalf("a running attempt was disturbed: %s %s", got.State, ex.Steps[0].State)
	}
}

// KIN-536 + KIN-538: of overlapping READY tasks the pinned one starts, whatever its age, and the others wait for it
// (the queue names the pinned task); unpinned, the oldest goes first.
func TestPinnedTaskWinsAnOverlapAndTheOthersWaitForIt(t *testing.T) {
	t.Parallel()
	e, _, ts := threeReady(t) // the same plan: they overlap
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true}, Candidate{ID: "r2", Tools: []string{"git"}, DiskHeavyAllowed: true})
	if _, err := e.svc.PinTaskAs(t.Context(), owner, ts[2].ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if got, _ := e.repo.Task(t.Context(), ts[2].ID); got.State != domain.TaskRunning {
		t.Fatalf("pinned task %s", got.State)
	}
	for _, old := range ts[:2] {
		if !e.ready(t, old.ID) {
			t.Fatalf("task %s started next to the pinned one that it overlaps", old.ID)
		}
	}
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 3})
	for _, it := range snapshot(t, q).Queue {
		if it.Kind == QueueItemTask && (it.Wait != WaitTaskOverlap || it.WaitDetail != ts[2].ID) {
			t.Fatalf("queue item %+v", it)
		}
	}
}
