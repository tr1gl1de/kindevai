package app_test

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

func (e *intakeEnv) waiting(t *testing.T) string {
	t.Helper()
	v, err := e.intake.ProjectIntake(t.Context(), alicePrincipal, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if v.Status.State != messaging.StateOK {
		t.Fatalf("waiting made the integration %q", v.Status.State)
	}
	return v.Status.Waiting
}

// KIN-348: a missing tag or project is no failure: the integration stays healthy and is asked less often.
func TestMissingTagOrProjectWaits(t *testing.T) {
	t.Parallel()
	for want, missing := range map[string]error{app.WaitingTag: app.ErrYouTrackTagMissing, app.WaitingProject: app.ErrYouTrackProjectMissing} {
		e := newIntakeEnv(t)
		if got := e.waiting(t); got != app.WaitingCheck {
			t.Fatalf("not asked yet: %q", got)
		}
		e.src.err = missing
		e.poll(t)
		if got := e.waiting(t); got != want || len(e.health.failures) != 0 || e.health.successes != 1 {
			t.Fatalf("waiting = %q, health %+v", got, e.health)
		}
		asked := len(e.src.queries)
		e.now = e.now.Add(app.WaitRecheck - time.Second)
		e.poll(t)
		if len(e.src.queries) != asked {
			t.Fatal("asked again before the recheck was due")
		}
		// A changed tag is checked at once.
		if _, err := e.intake.SetTriggerTag(t.Context(), owner, "p1", "other"); err != nil {
			t.Fatal(err)
		}
		if got := e.waiting(t); got != app.WaitingCheck {
			t.Fatalf("changed tag: %q", got)
		}
		e.poll(t)
		if got := e.waiting(t); got != want || len(e.src.queries) != asked+1 {
			t.Fatalf("changed tag: %q after %d queries", got, len(e.src.queries)-asked)
		}
		e.src.err = nil
		e.src.put(issue("KIN-1", 100, "jdoe", "other"))
		e.now = e.now.Add(app.WaitRecheck)
		e.poll(t)
		if got := e.waiting(t); got != "" || len(e.tasks.titles) != 1 {
			t.Fatalf("the tag exists: waiting %q, tasks %v", got, e.tasks.titles)
		}
	}
}

// Any other refusal is still a failure, also while waiting, and an outage does not end the wait.
func TestOtherRefusalsStayFailures(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	e.src.err = &app.StatusError{Status: 400, Detail: "Something else"}
	if err := e.intake.PollOnce(t.Context()); err == nil || len(e.health.failures) != 1 {
		t.Fatalf("err = %v, health %+v", err, e.health)
	}
	e = newIntakeEnv(t)
	e.src.err = app.ErrYouTrackTagMissing
	e.poll(t)
	e.src.err, e.now = errors.New("down"), e.now.Add(app.WaitRecheck)
	if err := e.intake.PollOnce(t.Context()); err == nil {
		t.Fatal("an outage was swallowed")
	}
	v, err := e.intake.ProjectIntake(t.Context(), alicePrincipal, "p1")
	if err != nil || v.Status.Waiting != app.WaitingTag || v.Status.State != messaging.StateDegraded {
		t.Fatalf("view %+v, %v", v.Status, err)
	}
}

// A new link or tag is checked within a tick, not after the poll interval.
func TestRunChecksANewBindingAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := newIntakeEnv(t)
		e.src.err = app.ErrYouTrackTagMissing
		go e.intake.Run(t.Context())
		time.Sleep(time.Second)
		synctest.Wait()
		e.src.mu.Lock()
		first := len(e.src.queries)
		e.src.mu.Unlock()
		if _, err := e.intake.SetTriggerTag(t.Context(), owner, "p1", "other"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		e.src.mu.Lock()
		defer e.src.mu.Unlock()
		if first != 1 || len(e.src.queries) != 2 || e.src.queries[1].Tag != "other" {
			t.Fatalf("queries %+v", e.src.queries)
		}
	})
}

// While YouTrack cannot be asked, a new binding causes one early poll, not one per tick.
func TestRunDoesNotHurryForEver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := newIntakeEnv(t)
		allows := &countingHealth{health: health{open: true}}
		e.intake.Health = allows
		go e.intake.Run(t.Context())
		time.Sleep(50 * time.Second)
		synctest.Wait()
		allows.mu.Lock()
		defer allows.mu.Unlock()
		if allows.asked > 2 {
			t.Fatalf("polled %d times in 50 s", allows.asked)
		}
	})
}

type countingHealth struct {
	health
	asked int
}

func (h *countingHealth) Allow(a string) bool {
	h.mu.Lock()
	h.asked++
	h.mu.Unlock()
	return h.health.Allow(a)
}
