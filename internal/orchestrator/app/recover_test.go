package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// accounts answers like the account store: an unknown or disabled account is domain.ErrNotFound.
type accounts struct {
	known map[string]auth.Principal
	err   error
}

func (a accounts) Principal(_ context.Context, id string) (auth.Principal, error) {
	if a.err != nil {
		return auth.Principal{}, a.err
	}
	if p, ok := a.known[id]; ok {
		return p, nil
	}
	return auth.Principal{}, domain.ErrNotFound
}

var everybody = accounts{known: map[string]auth.Principal{owner.UserID: owner, member.UserID: member}}

const (
	createPayload = `{"type":"create_task","title":"x"}`
	notePayload   = `{"type":"note_task","taskId":"t1","text":"n"}`
)

// left is an action a stopped process left accepted.
func left(svc *app.Service, id, payload string) domain.ActionRecord {
	typ := "unknown"
	if a, err := domain.ParseAction([]byte(payload)); err == nil {
		typ = string(a.Type)
	}
	return domain.ActionRecord{ID: id, ProjectID: "p1", Type: typ, Status: domain.StatusAccepted, Payload: payload,
		PayloadHash: domain.PayloadHash([]byte(payload)), ActorID: owner.UserID, CreatedAt: svc.Now().Add(-time.Minute)}
}

func addLeft(t *testing.T, repo *fakeRepo, a domain.ActionRecord) {
	t.Helper()
	if _, err := repo.AddAction(t.Context(), a); err != nil {
		t.Fatal(err)
	}
}

func (a *fakeAudit) kinds() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.entries {
		out = append(out, e.Kind)
	}
	return out
}

// KIN-592 AC1, AC6: the process stopped between running the action and storing the outcome. The next start runs it again on
// the same id, so the task is the first try's, and it ends applied.
func TestRestartBetweenExecuteAndOutcomeIsRecovered(t *testing.T) {
	t.Parallel()
	repo, au := &fakeRepo{outcomeErr: errors.New("stopped")}, &fakeAudit{}
	ex := createFor{byKey: map[string]string{}}
	if _, err := newSvc(repo, au, ex).Submit(t.Context(), owner, "p1", "", []byte(createPayload)); err == nil {
		t.Fatal("the outcome was stored")
	}
	id := repo.acts[0].ID
	if repo.acts[0].Status != domain.StatusAccepted || len(ex.byKey) != 1 {
		t.Fatalf("%+v, created %v", repo.acts[0], ex.byKey)
	}
	repo.outcomeErr = nil
	next := newSvc(repo, au, ex)
	for range 2 { // a second pass finds nothing to do
		if err := next.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
	}
	if a := repo.acts[0]; a.Status != domain.StatusApplied || a.TaskID != "t-new" || len(ex.byKey) != 1 || ex.byKey[id] == "" {
		t.Fatalf("%+v, created %v", a, ex.byKey)
	}
	want := []string{app.KindActionAccepted, app.KindActionRecovered, app.KindActionApplied}
	if got := au.kinds(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("audit %v, want %v", got, want)
	}
	if e := au.entries[1]; e.Actor != auditapp.System() || e.Details["on_behalf_of"] != owner.UserID {
		t.Fatalf("decision %+v", e)
	}
}

// KIN-592 AC1: only an action whose repeat is proven harmless runs again; every other type is closed for a person to decide.
func TestRecoveryRepeatsOnlyHarmlessTypes(t *testing.T) {
	t.Parallel()
	payloads := map[domain.ActionType]string{
		domain.ActionCreateTask:    createPayload,
		domain.ActionNoteTask:      notePayload,
		domain.ActionAnswer:        `{"type":"answer","taskId":"t1","text":"a"}`,
		domain.ActionCancelTask:    `{"type":"cancel_task","taskId":"t1"}`,
		domain.ActionInterruptTask: `{"type":"interrupt_task","taskId":"t1"}`,
		domain.ActionPauseTask:     `{"type":"pause_task","taskId":"t1"}`,
		domain.ActionResumeTask:    `{"type":"resume_task","taskId":"t1"}`,
		domain.ActionRevisePlan:    `{"type":"revise_plan","taskId":"t1","steps":[{}]}`,
		domain.ActionReorder:       `{"type":"reorder","taskIds":["t1"]}`,
		domain.ActionStartTask:     `{"type":"start_task","key":"ABC-1"}`,
		domain.ActionCreateIssue:   `{"type":"create_issue","title":"t"}`,
		domain.ActionCommentIssue:  `{"type":"comment_issue","key":"ABC-1","text":"x"}`,
		domain.ActionSetStage:      `{"type":"set_stage","key":"ABC-1","stage":"Review"}`,
		domain.ActionCreateReport:  `{"type":"create_report","title":"t","brief":"b"}`,
	}
	repeated := map[domain.ActionType]bool{domain.ActionCreateTask: true, domain.ActionNoteTask: true, domain.ActionAnswer: true,
		domain.ActionCreateIssue: true, domain.ActionCommentIssue: true, domain.ActionCreateReport: true}
	for _, typ := range domain.ActionTypes() {
		repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
		svc := newSvc(repo, au, ex)
		addLeft(t, repo, left(svc, "a1", payloads[typ]))
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		a := repo.acts[0]
		if repeated[typ] {
			if a.Status != domain.StatusApplied || len(ex.ids) != 1 || ex.ids[0] != "a1" {
				t.Errorf("%s: %+v, ran %v", typ, a, ex.ids)
			}
			continue
		}
		if a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted || len(ex.ids) != 0 {
			t.Errorf("%s: %+v, ran %v", typ, a, ex.ids)
		}
		if e := au.entries; len(e) != 1 || e[0].Kind != app.KindActionInterrupted || e[0].Details["cause"] != "not_repeatable" || e[0].Actor != auditapp.System() {
			t.Errorf("%s: audit %+v", typ, e)
		}
	}
}

// KIN-592 AC4: past the request key's window the same id would create a second task, so the action is not run; just inside
// it the time the execution may take counts too.
func TestRecoveryDoesNotRepeatPastTheKeyWindow(t *testing.T) {
	t.Parallel()
	for age, runs := range map[time.Duration]bool{
		requestkey.Window - app.ExecuteTimeout - time.Second: true,
		requestkey.Window - app.ExecuteTimeout:               false,
		requestkey.Window + time.Hour:                        false,
	} {
		repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
		svc := newSvc(repo, au, ex)
		a := left(svc, "a1", createPayload)
		a.CreatedAt = svc.Now().Add(-age)
		addLeft(t, repo, a)
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		got := repo.acts[0]
		if runs != (len(ex.ids) == 1) || runs != (got.Status == domain.StatusApplied) {
			t.Errorf("%s old: %+v, ran %v", age, got, ex.ids)
		}
		if !runs && (got.Reason != domain.ReasonInterrupted || au.entries[0].Details["cause"] != "too_old") {
			t.Errorf("%s old: %+v, audit %+v", age, got, au.entries)
		}
	}
}

// KIN-592 AC2: the rights are those at the recovery, not those the action was accepted with.
func TestRecoveryChecksTheRightsOfNow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		actors  accounts
		access  access
		payload string
		cause   string
	}{
		"account disabled":   {accounts{}, access{"p1/u-owner": true}, createPayload, "account_unavailable"},
		"right lost":         {everybody, access{}, createPayload, domain.ReasonForbidden},
		"task elsewhere now": {everybody, access{"p1/u-owner": true}, `{"type":"note_task","taskId":"t-other","text":"n"}`, domain.ReasonForeignTask},
		"unreadable":         {everybody, access{"p1/u-owner": true}, `{"type":"create_task"}`, domain.ReasonMalformed},
	} {
		repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
		svc := newSvc(repo, au, ex)
		svc.Access = c.access
		addLeft(t, repo, left(svc, "a1", c.payload))
		if err := svc.RecoverActions(t.Context(), c.actors); err != nil {
			t.Fatal(err)
		}
		if a := repo.acts[0]; a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted || len(ex.ids) != 0 {
			t.Errorf("%s: %+v, ran %v", name, a, ex.ids)
		}
		if got := au.kinds(); len(got) != 1 || got[0] != app.KindActionInterrupted || au.entries[0].Details["cause"] != c.cause {
			t.Errorf("%s: audit %+v", name, au.entries)
		}
	}
}

// KIN-592 AC3: a confirmed action runs as who confirmed it, never as its author; when that was not recorded it does not run.
func TestRecoveryRunsAConfirmedActionAsItsConfirmer(t *testing.T) {
	t.Parallel()
	hold := func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" }
	setup := func(t *testing.T) (*fakeRepo, *fakeAudit, *exec, *app.Service) {
		t.Helper()
		repo, au, ex := &fakeRepo{outcomeErr: errors.New("stopped")}, &fakeAudit{}, &exec{}
		old := newSvc(repo, au, ex)
		old.Access = access{"p1/u-owner": true, "p1/u-member": true}
		held, err := old.SubmitWith(t.Context(), owner, "p1", "", []byte(createPayload), hold)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Confirm(t.Context(), member, "p1", held.ID, app.Seen{PayloadHash: held.PayloadHash}); err == nil {
			t.Fatal("the outcome was stored")
		}
		if a := repo.acts[0]; a.Status != domain.StatusAccepted || a.ActorID != owner.UserID || a.ConfirmedBy != member.UserID {
			t.Fatalf("%+v", a)
		}
		repo.outcomeErr, ex.actors, ex.ids, au.entries = nil, nil, nil, nil
		return repo, au, ex, newSvc(repo, au, ex)
	}
	t.Run("as the confirmer", func(t *testing.T) {
		t.Parallel()
		repo, _, ex, svc := setup(t)
		svc.Access = access{"p1/u-member": true} // the author's rights are not asked for
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(ex.actors) != "[u-member]" || repo.acts[0].Status != domain.StatusApplied {
			t.Fatalf("ran as %v: %+v", ex.actors, repo.acts[0])
		}
	})
	t.Run("the confirmer lost the right", func(t *testing.T) {
		t.Parallel()
		repo, au, ex, svc := setup(t) // only the author may use the project now
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if len(ex.ids) != 0 || au.entries[0].Details["cause"] != domain.ReasonForbidden {
			t.Fatalf("ran as %v: %+v", ex.actors, repo.acts[0])
		}
	})
	t.Run("confirmer not recorded", func(t *testing.T) {
		t.Parallel()
		repo, au, ex, svc := setup(t)
		repo.acts[0].ConfirmedBy = "" // confirmed by the previous version
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if a := repo.acts[0]; len(ex.ids) != 0 || a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted ||
			au.entries[0].Details["cause"] != "confirmer_unknown" {
			t.Fatalf("ran as %v: %+v, audit %+v", ex.actors, a, au.entries)
		}
	})
}

// KIN-592 AC5: an action a live request is running is left to it, whether it was confirmed or accepted at once.
func TestRecoveryLeavesRunningActionsAlone(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(ctx context.Context, svc *app.Service) error{
		"submit": func(ctx context.Context, svc *app.Service) error {
			_, err := svc.Submit(ctx, owner, "p1", "", []byte(createPayload))
			return err
		},
		"confirm": func(ctx context.Context, svc *app.Service) error {
			held, err := svc.SubmitWith(ctx, owner, "p1", "", []byte(createPayload),
				func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
			if err != nil {
				return err
			}
			_, err = svc.Confirm(ctx, owner, "p1", held.ID, app.Seen{PayloadHash: held.PayloadHash})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
			svc := newSvc(repo, au, ex)
			running, goOn := make(chan struct{}), make(chan struct{})
			ex.hook = func() { close(running); <-goOn } // a second execution would panic
			var wg sync.WaitGroup
			var err error
			wg.Go(func() { err = start(t.Context(), svc) })
			<-running
			if rerr := svc.RecoverActions(t.Context(), everybody); rerr != nil {
				t.Error(rerr)
			}
			if a, _ := repo.Action(t.Context(), repo.acts[0].ID); a.Status != domain.StatusAccepted {
				t.Errorf("the recovery decided a running action: %+v", a)
			}
			close(goOn)
			wg.Wait()
			if err != nil || len(ex.ids) != 1 || repo.acts[0].Status != domain.StatusApplied {
				t.Fatalf("%v, ran %v: %+v", err, ex.ids, repo.acts[0])
			}
		})
	}
}

// KIN-592 AC5: two passes at the same time run an action once.
func TestConcurrentRecoveriesRunAnActionOnce(t *testing.T) {
	t.Parallel()
	repo, ex := &fakeRepo{}, &exec{}
	svc := newSvc(repo, &fakeAudit{}, ex)
	for i := range 20 {
		addLeft(t, repo, left(svc, fmt.Sprintf("a%d", i), notePayload))
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := svc.RecoverActions(t.Context(), everybody); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(ex.ids) != 20 {
		t.Fatalf("%d executions of 20 actions", len(ex.ids))
	}
}

// KIN-592: a result that comes after the action was closed does not reopen it.
func TestLateResultDoesNotReopenAClosedAction(t *testing.T) {
	t.Parallel()
	repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
	svc := newSvc(repo, au, ex)
	ex.hook = func() { // another process closes it meanwhile
		if err := repo.SetActionOutcome(t.Context(), repo.acts[0].ID, domain.StatusFailed, domain.ReasonInterrupted, domain.Outcome{}); err != nil {
			t.Error(err)
		}
	}
	rec, err := svc.Submit(t.Context(), owner, "p1", "", []byte(createPayload))
	if err != nil || rec.Status != domain.StatusFailed || rec.Reason != domain.ReasonInterrupted {
		t.Fatalf("%+v %v", rec, err)
	}
	if got := au.kinds(); fmt.Sprint(got) != fmt.Sprint([]string{app.KindActionAccepted}) {
		t.Fatalf("audit %v", got)
	}
}

// KIN-592: an action the recovery could not decide stays accepted for the next pass and does not hold up the others.
func TestRecoveryKeepsWhatItCouldNotDecide(t *testing.T) {
	t.Parallel()
	repo, ex := &fakeRepo{}, &exec{}
	svc := newSvc(repo, &fakeAudit{}, ex)
	addLeft(t, repo, left(svc, "a1", createPayload))
	addLeft(t, repo, left(svc, "a2", `{"type":"pause_task","taskId":"t1"}`))
	if err := svc.RecoverActions(t.Context(), accounts{err: errors.New("storage down")}); err == nil {
		t.Fatal("the failure is not reported")
	}
	if repo.acts[0].Status != domain.StatusAccepted || repo.acts[1].Reason != domain.ReasonInterrupted || len(ex.ids) != 0 {
		t.Fatalf("%+v", repo.acts)
	}
	if err := svc.RecoverActions(t.Context(), everybody); err != nil || repo.acts[0].Status != domain.StatusApplied {
		t.Fatalf("%v %+v", err, repo.acts[0])
	}
}

// KIN-592: more actions than one page holds are all decided; without an executor none is.
func TestRecoveryReadsEveryPage(t *testing.T) {
	t.Parallel()
	repo := &fakeRepo{}
	svc := newSvc(repo, &fakeAudit{}, nil)
	for i := range 250 {
		addLeft(t, repo, left(svc, fmt.Sprintf("a%d", i), notePayload))
	}
	open := func() int {
		list, err := repo.AcceptedActions(t.Context(), 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if err := svc.RecoverActions(t.Context(), everybody); err != nil || open() != 250 {
		t.Fatalf("%v, %d open", err, open())
	}
	svc.Executor = &exec{}
	if err := svc.RecoverActions(t.Context(), everybody); err != nil || open() != 0 {
		t.Fatalf("%v, %d open", err, open())
	}
}

// keyedCreated finds the tasks created under a key.
type keyedCreated struct {
	tasks
	byKey map[string]string
}

func (k keyedCreated) InProject(_ context.Context, _ string, _, keys []string) ([]domain.TaskRef, error) {
	var out []domain.TaskRef
	for _, key := range keys {
		if id, ok := k.byKey[key]; ok {
			out = append(out, domain.TaskRef{ID: id, RequestKey: key})
		}
	}
	return out, nil
}

// KIN-592: a try that fails during the recovery says nothing about the first one: the action waits for the next pass, and
// when the window ends it is closed with the task the first try created.
func TestRecoveryTriesAFailedActionAgainUntilTheWindowEnds(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{errors.New("database is locked"), context.DeadlineExceeded} {
		repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{err: failure}
		svc := newSvc(repo, au, ex)
		now := svc.Now()
		svc.Now = func() time.Time { return now }
		svc.Tasks = keyedCreated{byKey: map[string]string{"a1": "t-first"}}
		addLeft(t, repo, left(svc, "a1", createPayload))
		for range 2 {
			if err := svc.RecoverActions(t.Context(), everybody); !errors.Is(err, failure) {
				t.Fatalf("reported %v", err)
			}
		}
		if a := repo.acts[0]; a.Status != domain.StatusAccepted || len(ex.ids) != 2 || len(au.entries) != 0 {
			t.Fatalf("%+v, ran %v, audit %v", a, ex.ids, au.kinds())
		}
		now = now.Add(requestkey.Window)
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if a := repo.acts[0]; a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted || a.TaskID != "t-first" || len(ex.ids) != 2 {
			t.Fatalf("%+v, ran %v", a, ex.ids)
		}
	}
}

// KIN-592: a refusal during the recovery is shown as an interruption with the task there is; the audit has the real cause.
func TestRecoveryRefusedShowsAnInterruption(t *testing.T) {
	t.Parallel()
	for name, reported := range map[string]string{"found by its key": "", "named by the executor": "t-first"} {
		repo, au := &fakeRepo{}, &fakeAudit{}
		ex := &exec{result: domain.Outcome{TaskID: reported}, err: fmt.Errorf("%w: starts are off", domain.ErrRefused)}
		svc := newSvc(repo, au, ex)
		if reported == "" {
			svc.Tasks = keyedCreated{byKey: map[string]string{"a1": "t-first"}}
		}
		addLeft(t, repo, left(svc, "a1", createPayload))
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if a := repo.acts[0]; a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted || a.TaskID != "t-first" {
			t.Errorf("%s: %+v", name, a)
		}
		if e := au.entries; len(e) != 1 || e[0].Kind != app.KindActionInterrupted || e[0].Details["cause"] != "refused" || e[0].Details["error"] != "refused: starts are off" {
			t.Errorf("%s: audit %+v", name, e)
		}
	}
}

// KIN-592: a clock that was set back between the request and the confirmation does not stretch the window, and a time in the
// future is not trusted.
func TestRecoveryWindowCountsFromTheEarlierTime(t *testing.T) {
	t.Parallel()
	const h = time.Hour
	for name, c := range map[string]struct {
		created, confirmed time.Duration // before now
		runs               bool
	}{
		"confirmed after the request": {2 * h, h, true},
		"clock set back in between":   {h, 25 * h, false},
		"requested long before":       {25 * h, h, false},
		"requested in the future":     {-h, h, false},
		"confirmed in the future":     {h, -h, false},
	} {
		repo, au, ex := &fakeRepo{}, &fakeAudit{}, &exec{}
		svc := newSvc(repo, au, ex)
		a := left(svc, "a1", createPayload)
		a.Reason, a.ConfirmedBy = domain.ReasonNeedsConfirm, owner.UserID
		a.CreatedAt, a.ConfirmedAt = svc.Now().Add(-c.created), svc.Now().Add(-c.confirmed)
		addLeft(t, repo, a)
		if err := svc.RecoverActions(t.Context(), everybody); err != nil {
			t.Fatal(err)
		}
		if ran := len(ex.ids) == 1; ran != c.runs || !ran && au.entries[0].Details["cause"] != "too_old" {
			t.Errorf("%s: ran %v, %+v", name, ran, repo.acts[0])
		}
	}
}
