package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// trackers fakes the tracker context: local holds the projects on the built-in board.
type trackers struct {
	local  map[string]bool
	active bool
	used   []string
}

func (f *trackers) UsesYouTrack(_ context.Context, projectID string) (bool, error) {
	return !f.local[projectID], nil
}

func (f *trackers) CheckUseYouTrack(context.Context, auth.Principal, string) error {
	if f.active {
		return domain.ErrActiveTasks
	}
	return nil
}

func (f *trackers) UseYouTrack(_ context.Context, _ auth.Principal, projectID string) error {
	if f.active {
		return domain.ErrActiveTasks
	}
	f.used = append(f.used, projectID)
	delete(f.local, projectID)
	return nil
}

// KIN-248 (RFC §9): while a project uses the built-in board its YouTrack issues create no tasks, whatever the
// channel; nothing is lost: the poll cursor waits, so the issues arrive once the project is back on YouTrack.
func TestLocalTrackerPausesTheYouTrackIntake(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	tr := &trackers{local: map[string]bool{"p1": true}}
	e.svc.Trackers = tr
	e.src.put(issue("KIN-1", 100, "jdoe"))

	e.poll(t)
	if len(e.src.queries) != 0 {
		t.Fatalf("polled YouTrack for a local project: %+v", e.src.queries)
	}
	body, _ := json.Marshal(map[string]string{"issueId": "KIN-1"})
	if err := e.intake.HandleWebhook(t.Context(), messaging.InboundEvent{Topic: app.TopicYouTrackWebhook,
		DeliveryID: "hook/KIN-1/1", Payload: body}); err != nil {
		t.Fatal(err)
	}
	e.deliver(t)
	e.drain(t)
	if len(e.tasks.titles) != 0 {
		t.Fatalf("tasks of a local project: %+v", e.tasks.titles)
	}
	if _, err := e.intake.RunIssue(t.Context(), auth.Principal{UserID: alice, Login: "alice"}, "p1", "KIN-1"); !errors.Is(err, domain.ErrLocalTracker) {
		t.Fatalf("run by ID in a local project: %v", err)
	}

	delete(tr.local, "p1")
	e.now = t0.Add(time.Minute)
	e.poll(t)
	if len(e.tasks.titles) != 1 {
		t.Fatalf("tasks after switching back: %+v", e.tasks.titles)
	}
}

// A run by ID queued before the switch ends as rejected with a reason, not as a task.
func TestQueuedRunIsRejectedAfterTheSwitchToLocal(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	tr := &trackers{local: map[string]bool{}}
	e.svc.Trackers = tr
	e.src.put(issue("KIN-1", 100, "jdoe"))
	if _, err := e.intake.RunIssue(t.Context(), auth.Principal{UserID: alice, Login: "alice"}, "p1", "KIN-1"); err != nil {
		t.Fatal(err)
	}
	tr.local["p1"] = true
	e.deliver(t)
	e.drain(t)
	if len(e.tasks.titles) != 0 {
		t.Fatalf("tasks %+v", e.tasks.titles)
	}
	if r := e.record(t, "p1", "KIN-1"); r.Outcome != domain.OutcomeRejected || r.Reason != domain.ReasonLocalTracker {
		t.Fatalf("record %+v", r)
	}
}

// Review of KIN-248: an issue polled just before the switch is past the cursor, so it is recorded, not dropped.
func TestPolledIssueIsRecordedWhenTheSwitchOvertakesIt(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	tr := &trackers{local: map[string]bool{}}
	e.svc.Trackers = tr
	e.src.put(issue("KIN-1", 100, "jdoe"))
	if err := e.intake.PollOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	tr.local["p1"] = true
	e.drain(t)
	if r := e.record(t, "p1", "KIN-1"); r.Outcome != domain.OutcomeRejected || r.Reason != domain.ReasonLocalTracker {
		t.Fatalf("record %+v", r)
	}
	if len(e.tasks.titles) != 0 {
		t.Fatalf("tasks %+v", e.tasks.titles)
	}
}

// RFC §3.3: linking a YouTrack project makes YouTrack the project's tracker, unless agent tasks are active; then
// nothing is linked.
func TestLinkingYouTrackSwitchesTheTracker(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tr := &trackers{local: map[string]bool{"p1": true}, active: true}
	e.svc.Trackers = tr
	if _, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", "KIN", ""); !errors.Is(err, domain.ErrActiveTasks) {
		t.Fatalf("link with active tasks: %v", err)
	}
	tr.active = false
	if _, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", "KIN", ""); err != nil {
		t.Fatal(err)
	}
	if len(tr.used) != 1 || tr.local["p1"] {
		t.Fatalf("tracker not switched: %+v", tr)
	}
	// Saving the same link, or unlinking, leaves the choice of the tracker alone.
	tr.local["p1"] = true
	for _, sn := range []string{"KIN", ""} {
		if _, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", sn, ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.used) != 1 {
		t.Fatalf("switched again: %+v", tr.used)
	}
}

var _ app.Trackers = (*trackers)(nil)
