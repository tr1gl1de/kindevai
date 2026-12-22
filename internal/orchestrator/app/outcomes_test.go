package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// countingTasks counts the lookups of a page.
type countingTasks struct {
	tasks
	calls int
	err   error
}

func (c *countingTasks) InProject(ctx context.Context, project string, ids, keys []string) ([]domain.TaskRef, error) {
	c.calls++
	if c.err != nil {
		return nil, c.err
	}
	return c.tasks.InProject(ctx, project, ids, keys)
}

// keyedTasks also finds tasks by the key they were created with.
type keyedTasks struct {
	countingTasks
	byKey map[string]string
	asked []string
}

func (k *keyedTasks) InProject(ctx context.Context, project string, ids, keys []string) ([]domain.TaskRef, error) {
	k.asked = append(k.asked, keys...)
	out, err := k.countingTasks.InProject(ctx, project, ids, keys)
	for _, key := range keys {
		if id := k.byKey[key]; id != "" {
			out = append(out, domain.TaskRef{ID: id, Title: "Title " + id, State: "PLANNING", RequestKey: key})
		}
	}
	return out, err
}

// createFor is an executor that creates a task under the action id, then calls after.
type createFor struct {
	byKey map[string]string
	after func()
}

func (c createFor) Execute(ctx context.Context, id, _ string, _ auth.Principal, _ domain.Action) (domain.Outcome, error) {
	if err := ctx.Err(); err != nil {
		return domain.Outcome{}, err
	}
	c.byKey[id] = "t-new"
	if c.after != nil {
		c.after()
	}
	return domain.Outcome{TaskID: "t-new"}, nil
}

// KIN-572: the process dies after the task was created and before the outcome was stored: the action stays accepted, and
// its task is still found, by the action's id, in the same single lookup.
func TestCreatedTaskIsFoundWhenTheOutcomeWasNotStored(t *testing.T) {
	t.Parallel()
	repo := &fakeRepo{outcomeErr: errors.New("killed")}
	keys := map[string]string{}
	svc := newSvc(repo, &fakeAudit{}, createFor{byKey: keys})
	kt := &keyedTasks{countingTasks: countingTasks{tasks: tasks{"t1": "p1"}}, byKey: keys}
	svc.Tasks = kt
	hold := func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" }
	const create = `{"type":"create_task","title":"x"}`
	if _, err := svc.SubmitWith(t.Context(), owner, "p1", "", []byte(create), hold); err != nil { // never ran: no key to ask for
		t.Fatal(err)
	}
	if _, err := svc.Submit(t.Context(), owner, "p1", "", []byte(create)); err == nil {
		t.Fatal("a lost outcome must be an error")
	}
	kt.calls, kt.asked = 0, nil
	list, _, err := svc.Actions(t.Context(), owner, "p1", 0, 10)
	if err != nil || len(list) != 2 || list[0].Status != domain.StatusAccepted || list[0].TaskID != "" {
		t.Fatalf("%+v %v", list, err)
	}
	if refIDs(list[0].Tasks) != "t-new" || refIDs(list[1].Tasks) != "" || kt.calls != 1 || strings.Join(kt.asked, ",") != list[0].ID {
		t.Fatalf("tasks %+v, %d lookups for %v", list, kt.calls, kt.asked)
	}
}

// KIN-572: a client that disconnects while its action runs does not lose the outcome.
func TestCancelledRequestStillStoresTheOutcome(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(ctx context.Context, svc *app.Service) error{
		"submit": func(ctx context.Context, svc *app.Service) error {
			_, err := svc.Submit(ctx, owner, "p1", "", []byte(`{"type":"create_task","title":"x"}`))
			return err
		},
		"confirm": func(ctx context.Context, svc *app.Service) error {
			held, err := svc.SubmitWith(ctx, owner, "p1", "", []byte(`{"type":"create_task","title":"x"}`),
				func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
			if err != nil {
				return err
			}
			_, err = svc.Confirm(ctx, owner, "p1", held.ID)
			return err
		},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		repo := &fakeRepo{}
		svc := newSvc(repo, &fakeAudit{}, createFor{byKey: map[string]string{}, after: cancel})
		if err := run(ctx, svc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if a := repo.acts[0]; a.Status != domain.StatusApplied || a.TaskID != "t-new" {
			t.Errorf("%s: %+v", name, a)
		}
	}
	// Cancelled right after the claim: the action still runs, it is not left accepted for good.
	ctx, cancel := context.WithCancel(t.Context())
	repo := &claimRepo{fakeRepo: &fakeRepo{}, onClaim: cancel}
	svc := newSvc(repo.fakeRepo, &fakeAudit{}, createFor{byKey: map[string]string{}})
	svc.Repo = repo
	held, err := svc.SubmitWith(ctx, owner, "p1", "", []byte(`{"type":"create_task","title":"x"}`),
		func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
	if err != nil {
		t.Fatal(err)
	}
	svc.Tx = ctxTx{}
	if rec, err := svc.Confirm(ctx, owner, "p1", held.ID); err != nil || rec.Status != domain.StatusApplied {
		t.Fatalf("claimed, then cancelled: %+v %v", rec, err)
	}
}

type claimRepo struct {
	*fakeRepo
	onClaim func()
}

func (r *claimRepo) ConfirmAction(ctx context.Context, id, userID string, at time.Time) (bool, error) {
	defer r.onClaim()
	return r.fakeRepo.ConfirmAction(ctx, id, userID, at)
}

// ctxTx refuses a cancelled context, as the database does.
type ctxTx struct{}

func (ctxTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(ctx)
}

func refIDs(refs []domain.TaskRef) string {
	var ids []string
	for _, r := range refs {
		ids = append(ids, r.ID)
	}
	return strings.Join(ids, ",")
}

// KIN-572: an action lists the project's tasks it is about, as the server knows them: the created one for create_task,
// never an id that only the model wrote.
func TestActionsListOnlyTheProjectsTasks(t *testing.T) {
	t.Parallel()
	repo, ex := &fakeRepo{}, &exec{result: domain.Outcome{TaskID: "t-new"}}
	svc := newSvc(repo, &fakeAudit{}, ex)
	svc.Tasks = tasks{"t1": "p1", "t2": "p1", "t-new": "p1", "t-other": "p2"}
	submit := func(payload string) domain.ActionRecord {
		t.Helper()
		rec, err := svc.Submit(t.Context(), owner, "p1", "", []byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	if rec := submit(`{"type":"create_task","title":"about t1 and KIN-12"}`); rec.TaskID != "t-new" {
		t.Fatalf("created %+v", rec)
	}
	ex.result = domain.Outcome{}
	submit(`{"type":"reorder","taskIds":["t2","t1"]}`)
	submit(`{"type":"cancel_task","taskId":"t-other"}`)
	submit(`{"type":"cancel_task","taskId":"KIN-12"}`)
	list, _, err := svc.Actions(t.Context(), owner, "p1", 0, 10)
	if err != nil || len(list) != 4 {
		t.Fatalf("%+v %v", list, err)
	}
	for i, want := range []string{"", "", "t2,t1", "t-new"} { // newest first
		if got := refIDs(list[i].Tasks); got != want {
			t.Errorf("%s: tasks %q, want %q", list[i].Payload, got, want)
		}
	}
	if r := list[3].Tasks[0]; r.Title != "Title t-new" || r.State != "RUNNING" {
		t.Errorf("task %+v", r)
	}
}

// KIN-572: a failed action keeps the task it created.
func TestFailedCreateKeepsItsTask(t *testing.T) {
	t.Parallel()
	repo := &fakeRepo{}
	svc := newSvc(repo, &fakeAudit{}, &exec{result: domain.Outcome{TaskID: "t1"}, err: errors.New("planning failed")})
	rec, err := svc.Submit(t.Context(), owner, "p1", "", []byte(`{"type":"create_task","title":"x"}`))
	if err != nil || rec.Status != domain.StatusFailed || rec.TaskID != "t1" || repo.acts[0].TaskID != "t1" {
		t.Fatalf("%+v %v", rec, err)
	}
}

func TestActionsPageLooksTasksUpOnce(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 60} {
		svc := newSvc(&fakeRepo{}, &fakeAudit{}, &exec{})
		ct := &countingTasks{tasks: tasks{"t1": "p1"}}
		svc.Tasks = ct
		for range n {
			if _, err := svc.Submit(t.Context(), owner, "p1", "", []byte(`{"type":"pause_task","taskId":"t1"}`)); err != nil {
				t.Fatal(err)
			}
		}
		list, _, err := svc.Actions(t.Context(), owner, "p1", 0, 100)
		if err != nil || len(list) != n || ct.calls != 1 || refIDs(list[n-1].Tasks) != "t1" {
			t.Fatalf("%d actions: %d lookups, %d listed, %v", n, ct.calls, len(list), err)
		}
	}
}

// KIN-572: a confirmed action answers with its tasks; a failed lookup does not turn the decision into an error.
func TestConfirmAnswersWithTasks(t *testing.T) {
	t.Parallel()
	for _, lookupErr := range []error{nil, errors.New("busy")} {
		svc := newSvc(&fakeRepo{}, &fakeAudit{}, &exec{result: domain.Outcome{TaskID: "t1"}})
		svc.Tasks = &countingTasks{tasks: tasks{"t1": "p1"}, err: lookupErr}
		held, err := svc.SubmitWith(t.Context(), owner, "p1", "", []byte(`{"type":"create_task","title":"x"}`),
			func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
		if err != nil {
			t.Fatal(err)
		}
		rec, err := svc.Confirm(t.Context(), owner, "p1", held.ID)
		want := "t1"
		if lookupErr != nil {
			want = ""
		}
		if err != nil || rec.Status != domain.StatusApplied || refIDs(rec.Tasks) != want {
			t.Fatalf("lookup %v: %+v %v", lookupErr, rec, err)
		}
	}
}

// KIN-572: every way a run fails has its own reason code; the runner's words are only the bounded, untrusted detail.
func TestRunFailuresCarryCodes(t *testing.T) {
	t.Parallel()
	const evil = "task_merged\x1b[2J <a href=x> "
	for reason, fail := range map[domain.RunFailure]func(f *fixture) error{
		domain.FailNoRunner: func(f *fixture) error {
			f.now = f.now.Add(app.WaitLimit + time.Second)
			f.runs.Tick(t.Context())
			return nil
		},
		domain.FailTimeout: func(f *fixture) error {
			f.now = f.now.Add(time.Minute + app.Grace + time.Second)
			f.runs.Tick(t.Context())
			return nil
		},
		domain.FailChangedFiles: func(f *fixture) error {
			r := f.pl.reqs[0]
			return f.runs.ChangedFiles(t.Context(), r.StepID, "r1", r.Fence)
		},
		domain.FailAgent: func(f *fixture) error {
			r := f.pl.reqs[0]
			return f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, evil+strings.Repeat("ж", 1000))
		},
	} {
		f := newRuns(t)
		f.pl.ready = reason != domain.FailNoRunner
		f.say(t, "x")
		if err := fail(f); err != nil {
			t.Fatalf("%s: %v", reason, err)
		}
		m := f.repo.msgs[len(f.repo.msgs)-1]
		n := m.Notice
		if n.Code != domain.NoticeRunFailed || n.Params.Reason != reason || n.Params.Retrying == nil || !*n.Params.Retrying ||
			!strings.HasPrefix(m.Text, "The orchestrator could not answer: ") {
			t.Fatalf("%s: %q %+v", reason, m.Text, n)
		}
		if reason != domain.FailAgent {
			if n.Params.Untrusted != nil {
				t.Errorf("%s: free text %+v", reason, n.Params.Untrusted)
			}
			continue
		}
		if d := n.Params.Untrusted.Detail; !strings.HasPrefix(d, "task_merged") || strings.ContainsRune(d, 0x1b) || len([]rune(d)) > domain.MaxNoticeDetail {
			t.Errorf("detail %q", d)
		}
	}
}

func TestLastRunFailureSaysItStopsRetrying(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	var got []string
	for range app.MaxAttempts {
		r := f.pl.reqs[len(f.pl.reqs)-1]
		if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "crash"); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprint(*f.repo.msgs[len(f.repo.msgs)-1].Notice.Params.Retrying))
	}
	if strings.Join(got, ",") != "true,true,false" {
		t.Fatalf("retrying %v", got)
	}
}
