package main

import (
	"context"
	"fmt"
	"slices"
	"time"

	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerwf "github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflow"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-247: the demo's blockers and agent queue. The seed leaves both online runners at work, cards of the board with
// agent tasks (one working, one waiting with a high priority), a step whose runner went offline and a chain of
// blocked-by cards, so the two pages show what they show on a busy installation.

// demoParallel is the parallel-step limit of the seeded runners: one step each, so the rest of the work queues.
const demoParallel = 1

// How long ago the attempts still running at the seed's "now" began; shorter than the usual run, so the queue shows a
// time left.
const (
	demoWorkingFor  = 9 * time.Minute  // demoEndWorking
	demoNextStepFor = 14 * time.Minute // demoEndRunning: its second step
)

// wireDemoReadModels lets the blockers and queues pages read the demo as seeded. The seeded runners have no live
// session (their heartbeats are in-process), so the directory would call them offline; the demo scheduler's only
// candidate has no load limit, so nothing would queue; and a pinned demo reads as of its "now", like the Overview.
// They get a view of the workflow of their own: the demo runner that plays live tasks is not affected. No-op outside
// demo mode. Call it once the workflow is fully wired: the view is a copy.
func wireDemoReadModels(demo *demoInfo, wf *workflowapp.Service, queues *workflowhttp.QueuesHandler, blockers *trackerhttp.BlockersHandler) {
	if demo == nil {
		return
	}
	now := demoClockFor(demo)
	dir := demoDirectory{next: queues.Queues.Runners, online: demo.OnlineRunners}
	view := *wf
	view.Now, view.Runners = now, dir
	view.StartAllReady = true // the demo's READY tasks are played one by one, not planned in waves (KIN-536)
	queues.Queues.Service, queues.Queues.Runners = &view, dir
	blockers.Blockers.Now = now
	if w, ok := blockers.Blockers.Work.(trackerwf.Blockers); ok {
		if tasks, ok := w.Tasks.(*workflowapp.TaskBlockers); ok {
			tasks.Service, tasks.Runners = &view, dir
		}
	}
}

// demoDirectory is the runners' directory with the seeded online runners online, and the candidates it implies.
type demoDirectory struct {
	next   workflowapp.RunnerDirectory
	online []string
}

func (d demoDirectory) QueueRunners(ctx context.Context) ([]workflowapp.QueueRunner, error) {
	rs, err := d.next.QueueRunners(ctx)
	for i := range rs {
		if rs[i].Availability == workflowapp.RunnerOffline && slices.Contains(d.online, rs[i].ID) {
			rs[i].Availability = workflowapp.RunnerOnline
		}
	}
	return rs, err
}

func (d demoDirectory) Candidates(ctx context.Context, projectID string) ([]workflowapp.Candidate, error) {
	rs, err := d.QueueRunners(ctx)
	var out []workflowapp.Candidate
	for _, r := range rs {
		if r.Availability == workflowapp.RunnerOnline && slices.Contains(r.ProjectIDs, projectID) {
			out = append(out, workflowapp.Candidate{ID: r.ID, Tools: []string{"git", "claude", "codex"}, DiskHeavyAllowed: true,
				MaxParallel: r.MaxParallel})
		}
	}
	return out, err
}

// plannerPass is the workflow's repository for a scheduler pass that only hands out planner runs: the seed plans one
// task after another, and the READY tasks planned before must not start meanwhile.
type plannerPass struct{ workflowapp.Repository }

func (plannerPass) ReadyQueue(context.Context) ([]workflowapp.StartEntry, error)     { return nil, nil }
func (plannerPass) ExecutionQueue(context.Context) ([]workflowapp.StartEntry, error) { return nil, nil }

// schedulePlanner runs one scheduler pass for the planner runs alone.
func (s *demoSeeder) schedulePlanner(runnerID string) ([]demoAssign, error) {
	repo := s.wf.Repo
	s.wf.Repo = plannerPass{repo}
	defer func() { s.wf.Repo = repo }()
	return s.schedule(runnerID)
}

// startNext claims the task's next step for the runner and starts its attempt age before the seed's "now"; nobody
// finishes it.
func (s *demoSeeder) startNext(runnerID string, age time.Duration) error {
	s.clk.Set(s.now.Add(-age))
	as, err := s.schedule(runnerID)
	if err != nil {
		return err
	}
	ex := runnerExecutions{s.wf}
	for _, a := range as {
		if err := ex.StartAttempt(s.ctx, a.Runner, a.StepID, a.Fence, s.clk.Now(), a.Agent); err != nil {
			return err
		}
	}
	return s.poll()
}

// loseRunner plays the task's first attempt on its runner, which then goes offline: the next phase of the step needs
// the work branch on that machine, so the task waits for it.
func (s *demoSeeder) loseRunner(t demoTask) error {
	as, err := s.schedule(s.runnerIDs[t.Runner])
	if err != nil {
		return err
	}
	for _, a := range as {
		if err := s.playStep(a, t); err != nil {
			return fmt.Errorf("step %s: %w", a.StepKey, err)
		}
	}
	if _, err := s.schedule(s.online[0]); err != nil {
		return err
	}
	return s.poll()
}

// limitRunners sets the runners' parallel-step limit, as the Owner does on the runner page.
func (s *demoSeeder) limitRunners() error {
	for _, r := range demoRunners {
		if id, ok := s.runnerIDs[r.Host]; ok && r.State != string(runnersdomain.StatusPending) {
			if _, err := s.runnerSvc.SetMaxParallelSteps(s.ctx, s.owner, id, demoParallel); err != nil {
				return fmt.Errorf("limit of %s: %w", r.Host, err)
			}
		}
	}
	return nil
}

// createStoryTask creates the story's task: from its card on the board ("Run with agent", which starts the planner)
// or by hand.
func (s *demoSeeder) createStoryTask(t demoTask) (string, error) {
	if t.Card {
		card, ok := s.cards[t.Title]
		if !ok {
			return "", fmt.Errorf("no card %q on the board", t.Title)
		}
		return s.wf.StartForLocalIssue(s.ctx, workflowapp.LocalIssueRun{ProjectID: s.projects[t.Project], IssueID: card.ID,
			IssueKey: card.Key, Title: t.Title, Principal: s.owner})
	}
	task, err := s.wf.CreateTask(s.ctx, s.projects[t.Project], t.Title, t.Issue, s.owner.UserID)
	return task.ID, err
}
