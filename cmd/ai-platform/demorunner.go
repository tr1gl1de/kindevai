package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The demo runner (KIN-169): in demo mode an in-process runner plays the tasks planned live with the Demo mock
// planner, so a presenter sees a run reach the end on stage. It plays the mock agent's scenario through the review
// loop — implement (with test evidence, changed files and two sample artifacts), an independent review, the publish of
// the reviewed head — with a pause of `pace` per phase, then lets the pull request's CI pass on the in-process fake
// GitHub so the policy-gated merge completes the task. It never plays a seeded task (the marker lists them), never
// runs a pass of the global scheduler (leases and other tasks are left alone) and makes no outbound call.

// defaultDemoPace is the pause of each phase of a live demo run; maxDemoPace keeps a phase well within the lease of
// its claim (the demo runner never renews one).
const (
	defaultDemoPace = 3 * time.Second
	maxDemoPace     = workflowapp.DefaultLeaseTTL / 4
)

// demoLiveStates are the states in which the demo runner looks at a live task.
var demoLiveStates = []workflow.TaskState{workflow.TaskReady, workflow.TaskRunning, workflow.TaskBlocked, workflow.TaskVerifying}

// wireDemoMode turns the workflow to demo mode: pull requests, CI and merges go to the in-process fake GitHub, mock
// plans run the review loop and the scheduler's only candidate is the in-process demo runner (the scheduler itself
// is off in demo mode; ScheduleTask of the demo runner is the only pass). nil outside demo mode, which changes nothing.
func wireDemoMode(demo *demoInfo, wf *workflowapp.Service) *demoGitHub {
	if demo == nil {
		return nil
	}
	gh := newDemoGitHub()
	wf.PullRequests, wf.CI = gh, gh
	if len(demo.OnlineRunners) == 0 {
		return gh
	}
	wf.MockReviewLoop = true
	runner := demo.OnlineRunners[0]
	wf.Runners = demoLiveRunners{id: runner}
	wf.Dispatcher = &demoLiveDispatcher{next: wf.Dispatcher, runner: runner}
	return gh
}

// demoLiveRunners offers the demo runner (a seeded online runner) as the only candidate.
type demoLiveRunners struct{ id string }

func (r demoLiveRunners) Candidates(context.Context, string) ([]workflowapp.Candidate, error) {
	return []workflowapp.Candidate{{ID: r.id, Tools: []string{"git"}, DiskHeavyAllowed: true}}, nil
}

// demoLiveDispatcher keeps the demo runner's assignments for it to play; other runners' commands go on as usual.
type demoLiveDispatcher struct {
	next   workflowapp.Dispatcher
	runner string
	mu     sync.Mutex
	sent   []workflowapp.Assignment
}

func (d *demoLiveDispatcher) Assign(ctx context.Context, runnerID string, a workflowapp.Assignment) error {
	if runnerID != d.runner {
		if d.next == nil {
			return nil
		}
		return d.next.Assign(ctx, runnerID, a)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, a)
	return nil
}

// Cancel of a demo runner attempt needs nothing: its next report is refused as stale and it stops playing.
func (d *demoLiveDispatcher) Cancel(ctx context.Context, runnerID, stepID string, fence int64, reason string) error {
	if runnerID == d.runner || d.next == nil {
		return nil
	}
	return d.next.Cancel(ctx, runnerID, stepID, fence, reason)
}

func (d *demoLiveDispatcher) take() []workflowapp.Assignment {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.sent
	d.sent = nil
	return out
}

// demoPlayer is the demo runner: it plays the live tasks.
type demoPlayer struct {
	wf     *workflowapp.Service
	gh     *demoGitHub
	disp   *demoLiveDispatcher
	demo   *demoInfo
	seeded map[string]bool
	pace   time.Duration
	logger *slog.Logger
	ciSeen map[string]time.Time // head → when the demo runner first saw its pull request
	ciDone map[string]bool      // heads whose CI passed
	// recovered lists the live tasks whose attempts left over from before this process started were failed.
	recovered map[string]bool
}

// startDemoRunner runs the demo runner until ctx ends; the returned stop waits. A no-op outside demo mode.
func startDemoRunner(ctx context.Context, demo *demoInfo, wf *workflowapp.Service, gh *demoGitHub, pace time.Duration,
	logger *slog.Logger) (stop func()) {
	disp, ok := wf.Dispatcher.(*demoLiveDispatcher)
	if demo == nil || gh == nil || !ok {
		return func() {}
	}
	r := &demoPlayer{wf: wf, gh: gh, disp: disp, demo: demo, seeded: map[string]bool{}, pace: pace, logger: logger,
		ciSeen: map[string]time.Time{}, ciDone: map[string]bool{}, recovered: map[string]bool{}}
	for _, id := range demo.Tasks {
		r.seeded[id] = true
	}
	poll := min(max(pace/4, 10*time.Millisecond), time.Second)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			if err := r.pass(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("demo runner pass", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}

// pass plays every live task once: schedules its steps and plays their attempts, or passes its pull request's CI.
func (r *demoPlayer) pass(ctx context.Context) error {
	ids, err := r.liveTasks(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return nil
		}
		t, err := r.wf.Task(ctx, id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if t.State == workflow.TaskVerifying {
			errs = append(errs, r.passCI(ctx, id))
			continue
		}
		if !r.recovered[id] {
			if err := r.recover(ctx, id); err != nil {
				errs = append(errs, err)
				continue
			}
			r.recovered[id] = true
		}
		if err := r.wf.ScheduleTask(ctx, id); err != nil {
			errs = append(errs, err)
			continue
		}
		for _, a := range r.disp.take() {
			if err := r.play(ctx, a); err != nil && ctx.Err() == nil && !errors.Is(err, runners.ErrStaleAttempt) &&
				!errors.Is(err, runners.ErrEventRejected) { // a cancelled task or a rolled-back claim: nothing to play
				errs = append(errs, fmt.Errorf("task %s step %s: %w", a.TaskID, a.StepKey, err))
			}
		}
	}
	return errors.Join(errs...)
}

// liveTasks are the tasks planned live by the mock planner, never a seeded one.
func (r *demoPlayer) liveTasks(ctx context.Context) ([]string, error) {
	var out []string
	for _, st := range demoLiveStates {
		ids, err := r.wf.Repo.TasksInState(ctx, st)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			if r.seeded[id] {
				continue
			}
			t, err := r.wf.Repo.Task(ctx, id)
			if err != nil {
				return nil, err
			}
			if r.demo.Tasks == nil && !t.CreatedAt.After(r.demo.SeededAt) { // a marker from before KIN-169
				continue
			}
			if t.PlanRevision == 0 {
				continue
			}
			rev, err := r.wf.Repo.Revision(ctx, id, t.PlanRevision)
			if err != nil {
				return nil, err
			}
			if rev.CreatedBy() == workflowapp.MockPlanner && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// recover fails the demo runner's attempts of a live task left over from an earlier process (a restart, or a stop
// mid-phase): nothing plays them any more and their leases are never reaped while the scheduler is off, so they are
// failed like a runner that lost its process, and the step's retry runs. Done once per task and process.
func (r *demoPlayer) recover(ctx context.Context, taskID string) error {
	e, err := r.wf.Repo.RunningExecution(ctx, taskID)
	if errors.Is(err, workflow.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	ex := runnerExecutions{r.wf}
	for _, st := range e.Steps {
		if st.RunnerID != r.disp.runner || st.State != workflow.StepClaimed && st.State != workflow.StepRunning {
			continue
		}
		now := time.Now().UTC()
		if st.State == workflow.StepClaimed {
			if err := ex.StartAttempt(ctx, st.RunnerID, st.ID, st.Fence, now, st.Agent); err != nil {
				return err
			}
		}
		if err := ex.FailAttempt(ctx, st.RunnerID, st.ID, st.Fence, "the demo runner restarted: the attempt was lost", now); err != nil {
			return err
		}
	}
	return nil
}

// wait pauses one phase; false when ctx ended.
func (r *demoPlayer) wait(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(r.pace):
		return true
	}
}

// play plays one attempt as a runner running the mock agent would report it.
func (r *demoPlayer) play(ctx context.Context, a workflowapp.Assignment) error {
	if planning(a.StepID) {
		return nil // only the scheduler plans; the demo runner plays execution steps
	}
	runner := r.disp.runner
	ex := runnerExecutions{r.wf}
	if err := ex.StartAttempt(ctx, runner, a.StepID, a.Fence, time.Now().UTC(), a.Agent); err != nil {
		return err
	}
	if !r.wait(ctx) {
		return nil
	}
	scenario := mockScenario(a.StepKey)
	switch a.Role {
	case workflow.StepRolePublisher:
		e, err := r.wf.Execution(ctx, a.ExecutionID)
		if err != nil {
			return err
		}
		if err := ex.RecordPush(ctx, runner, a.StepID, a.Fence, protocol.WorkspacePushed{Repository: a.Repository,
			Branch: e.WorkBranch(a.StepID), HeadSHA: a.DiffHead}); err != nil {
			return err
		}
	case workflow.StepRoleReviewer:
		b, err := json.Marshal(workflow.Review{Verdict: workflow.VerdictApprove, Findings: []workflow.Finding{},
			Summary: "The mock change stays in its scope and its tests pass."})
		if err != nil {
			return err
		}
		if err := ex.RecordAgentReport(ctx, runner, a.StepID, a.Fence, protocol.AgentReport{Result: string(b)}); err != nil {
			return err
		}
	default:
		switch {
		case scenario == protocol.ScenarioFail, scenario == protocol.ScenarioFlaky && a.Fence == 1:
			return ex.FailAttempt(ctx, runner, a.StepID, a.Fence, "the mock agent exited with status 1", time.Now().UTC())
		case scenario == protocol.ScenarioCrash:
			return ex.FailAttempt(ctx, runner, a.StepID, a.Fence, "the mock agent was killed (signal: killed)", time.Now().UTC())
		case scenario == protocol.ScenarioHang, scenario == protocol.ScenarioGate, scenario == protocol.ScenarioScope:
			return nil // runs until the presenter cancels the task
		}
		if err := r.implement(ctx, a); err != nil {
			return err
		}
	}
	return ex.CompleteAttempt(ctx, runner, a.StepID, a.Fence, time.Now().UTC())
}

// demoChangedFile is the file the mock agent changes (inside the mock plan's scope).
var demoChangedFile = workflowapp.MockScope + "/demo-change.md"

// implement reports an implementer attempt: test evidence, the changed files, two sample artifacts and the handoff.
func (r *demoPlayer) implement(ctx context.Context, a workflowapp.Assignment) error {
	runner := r.disp.runner
	ex := runnerExecutions{r.wf}
	if a.TestCommand != "" {
		if err := ex.RecordTests(ctx, runner, a.StepID, a.Fence, protocol.TestResult{Command: a.TestCommand,
			DurationMS: r.pace.Milliseconds(), Output: "ok  \tdemo/mock\t0.412s\n"}); err != nil {
			return err
		}
	}
	head := demoSHA("live", a.StepID, fmt.Sprint(a.Fence))
	if err := r.wf.RecordChanges(ctx, a.StepID, runner, a.Fence, workflow.WorkChanges{BaseSHA: demoSHA("base", a.Repository),
		HeadSHA: head, Files: []string{demoChangedFile}, Total: 1}); err != nil {
		return err
	}
	for _, f := range demoArtifacts(a, head) {
		sum := sha256.Sum256(f.body)
		_, err := r.wf.StoreArtifact(ctx, workflowapp.ArtifactAttempt{Runner: runner, Step: a.StepID, Fence: a.Fence},
			workflowapp.ArtifactManifest{Name: f.name, Size: int64(len(f.body)), SHA256: hex.EncodeToString(sum[:])},
			bytes.NewReader(f.body))
		if err != nil {
			return fmt.Errorf("artifact %s: %w", f.name, err)
		}
	}
	handoff, err := json.Marshal(workflow.Handoff{Summary: "Mock agent: changed " + demoChangedFile + " with tests.",
		Docs: []string{}, OpenQuestions: []string{}, DocsNotApplicable: "demo run, no user-facing documentation"})
	if err != nil {
		return err
	}
	return ex.RecordAgentReport(ctx, runner, a.StepID, a.Fence, protocol.AgentReport{Result: string(handoff)})
}

type demoFile struct {
	name string
	body []byte
}

// demoArtifacts are the sample files an implementer attempt returns (KIN-131): a markdown report and a CSV, both
// previewed in the task's Files panel (KIN-135).
func demoArtifacts(a workflowapp.Assignment, head string) []demoFile {
	report := strings.Join([]string{
		"# Demo run report",
		"",
		"The mock agent implemented step **" + a.StepKey + "** in `" + a.Repository + "`.",
		"",
		"- Changed: `" + demoChangedFile + "`",
		"- Head: `" + head[:12] + "`",
		"- Tests: passed",
		"",
	}, "\n")
	csv := "file,change,lines\n" + demoChangedFile + ",modified,12\n"
	return []demoFile{{"demo-report.md", []byte(report)}, {"changed-files.csv", []byte(csv)}}
}

// passCI lets the CI of the task's open pull requests pass a phase after they opened, as a GitHub webhook would
// report it; the merge gate then merges (L0/L1 by policy, L2/L3 after the Owner's integrate_dev approval).
func (r *demoPlayer) passCI(ctx context.Context, taskID string) error {
	if r.wf.ChangeSets == nil {
		return nil
	}
	arts, err := r.wf.ChangeSets.TaskArtifacts(ctx, taskID)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, a := range arts {
		if a.State != workflow.ArtifactOpen || a.Merge == workflow.MergeMerged || r.ciDone[a.HeadSHA] {
			continue
		}
		seen, ok := r.ciSeen[a.HeadSHA]
		if !ok {
			r.ciSeen[a.HeadSHA] = now
			continue
		}
		if now.Sub(seen) < r.pace {
			continue
		}
		r.gh.setCI(a.HeadSHA, workflowapp.CIStatus{State: workflow.CIPassed})
		err := r.wf.Tx.InTx(ctx, func(ctx context.Context) error {
			_, err := r.wf.CIEvent(ctx, a.Repository, a.Branch, a.HeadSHA, "demo-"+a.HeadSHA)
			return err
		})
		if err != nil {
			return err
		}
		r.ciDone[a.HeadSHA] = true
	}
	return nil
}
