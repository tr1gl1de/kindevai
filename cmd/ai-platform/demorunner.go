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
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The demo runner (KIN-169): in demo mode an in-process runner plays the tasks planned live with the Demo mock
// planner, and the seeded plans the presenter approves live (KIN-191), so a presenter sees a run reach the end on stage. It plays the mock agent's scenario through the review
// loop — implement (with test evidence, changed files and two sample artifacts), an independent review, the publish of
// the reviewed head — with a pause of `pace` per phase, then lets the pull request's CI pass on the in-process fake
// GitHub so the policy-gated merge completes the task. It plays the tasks the demo planner planned ("Plan with AI" and
// "Demo" plan with it in demo mode, KIN-184) and the seeded plans moved on live — never a seeded story nobody touched
// (demoInfo.Still) —, never runs a pass of the global scheduler (leases and other tasks are left alone) and makes no outbound call.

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
// Call it after wirePublishing and before msg.start: a CI check left in the queue finds the CI results remembered.
func wireDemoMode(ctx context.Context, demo *demoInfo, wf *workflowapp.Service) (*demoGitHub, error) {
	if demo == nil {
		return nil, nil
	}
	last := demo.PullRequests
	if last == nil { // a marker from before KIN-184: stay clear of whatever its seed numbered
		last = map[string]int{}
		for _, p := range demoProjects {
			for _, r := range p.Repos {
				last[r.Owner+"/"+r.Name] = demoLegacyFirstPR
			}
		}
	}
	gh := newDemoGitHub(last)
	if err := gh.remember(ctx, wf.ChangeSets); err != nil {
		return nil, err
	}
	wf.PullRequests, wf.CI = gh, gh
	if len(demo.OnlineRunners) == 0 {
		return gh, nil
	}
	wf.MockReviewLoop = true
	wf.DemoPlanner = true // KIN-184: "Plan with AI" plays the demo run
	runner := demo.OnlineRunners[0]
	wf.Runners = demoLiveRunners{id: runner}
	wf.Dispatcher = &demoLiveDispatcher{next: wf.Dispatcher, runner: runner}
	return gh, nil
}

// demoLiveRunners offers the demo runner (a seeded online runner) as the only candidate, with the CLIs the seeded
// runners have: a seeded plan routes its steps to them (KIN-191), the demo planner's plan to the mock agent.
type demoLiveRunners struct{ id string }

func (r demoLiveRunners) Candidates(context.Context, string) ([]workflowapp.Candidate, error) {
	// Chats: it answers task chat questions too (KIN-421, playChat).
	return []workflowapp.Candidate{{ID: r.id, Tools: []string{"git", "claude", "codex"}, DiskHeavyAllowed: true, Chats: true}}, nil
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
	pace   time.Duration
	logger *slog.Logger
	ciSeen map[string]time.Time // head → when the demo runner first saw its pull request
	ciDone map[string]bool      // heads whose CI passed
	// recovered lists the live tasks whose attempts left over from before this process started were failed.
	recovered map[string]bool
	// lastRecheck is when the pull requests with passed CI were last checked again (recheckPassedCI).
	lastRecheck time.Time
	// chats are the chat answers being played (playChat), waited for on stop.
	chats *sync.WaitGroup
	// seeded are the seeded tasks (demoInfo.Tasks); still those whose seeded plans stay as seeded (demoInfo.Still).
	seeded, still map[string]bool
}

// startDemoRunner runs the demo runner until ctx ends; the returned stop waits. A no-op outside demo mode.
func startDemoRunner(ctx context.Context, demo *demoInfo, wf *workflowapp.Service, gh *demoGitHub, pace time.Duration,
	logger *slog.Logger) (stop func()) {
	disp, ok := wf.Dispatcher.(*demoLiveDispatcher)
	if demo == nil || gh == nil || !ok {
		return func() {}
	}
	r := &demoPlayer{wf: wf, gh: gh, disp: disp, pace: pace, logger: logger,
		ciSeen: map[string]time.Time{}, ciDone: map[string]bool{}, recovered: map[string]bool{}, seeded: setOf(demo.Tasks),
		still: demo.stillTasks()}
	poll := min(max(pace/4, 10*time.Millisecond), time.Second)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	r.chats = &wg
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
	errs := []error{r.recheckPassedCI(ctx), r.answerChats(ctx)}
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

// liveTasks are the tasks planned live by the demo (mock) planner (a seeded task once the presenter planned it live,
// KIN-184) and the tasks whose seeded plan the presenter moved on live: a seeded plan approval approved in the
// Approval Center (KIN-191). The seeded stories nobody touched (demoInfo.Still) stay as seeded.
func (r *demoPlayer) liveTasks(ctx context.Context) ([]string, error) {
	var out []string
	for _, st := range demoLiveStates {
		ids, err := r.wf.Repo.TasksInState(ctx, st)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			t, err := r.wf.Repo.Task(ctx, id)
			if err != nil {
				return nil, err
			}
			if t.PlanRevision == 0 {
				continue
			}
			rev, err := r.wf.Repo.Revision(ctx, id, t.PlanRevision)
			if err != nil {
				return nil, err
			}
			movedLive := r.seeded[id] && !r.still[id] // a seeded plan the presenter approved
			if (rev.CreatedBy() == workflowapp.MockPlanner || movedLive) && !slices.Contains(out, id) {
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
			Summary: "The change stays in its scope and its tests pass."})
		if err != nil {
			return err
		}
		if err := ex.RecordAgentReport(ctx, runner, a.StepID, a.Fence, protocol.AgentReport{Result: string(b)}); err != nil {
			return err
		}
	default:
		switch {
		case scenario == protocol.ScenarioFail, scenario == protocol.ScenarioFlaky && a.Fence == 1:
			return ex.FailAttempt(ctx, runner, a.StepID, a.Fence, "the agent exited with status 1", time.Now().UTC())
		case scenario == protocol.ScenarioCrash:
			return ex.FailAttempt(ctx, runner, a.StepID, a.Fence, "the agent was killed (signal: killed)", time.Now().UTC())
		case scenario == protocol.ScenarioHang, scenario == protocol.ScenarioGate, scenario == protocol.ScenarioScope:
			return nil // runs until the presenter cancels the task
		}
		if err := r.implement(ctx, a); err != nil {
			return err
		}
	}
	return ex.CompleteAttempt(ctx, runner, a.StepID, a.Fence, time.Now().UTC())
}

// demoChangedFile is the file the demo agent changes inside the step's scope (the demo plan's: MockScope).
// A scope entry that is no plain directory (empty, the root, a file such as pyproject.toml) falls back to MockScope.
func demoChangedFile(a workflowapp.Assignment) string {
	dir := workflowapp.MockScope
	if len(a.Scope) > 0 {
		if d := path.Clean(a.Scope[0]); d != "." && d != "/" && !strings.HasPrefix(d, "..") && path.Ext(d) == "" {
			dir = strings.TrimPrefix(d, "/")
		}
	}
	return dir + "/change-notes.md"
}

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
	changed := demoChangedFile(a)
	if err := r.wf.RecordChanges(ctx, a.StepID, runner, a.Fence, workflow.WorkChanges{BaseSHA: demoSHA("base", a.Repository),
		HeadSHA: head, Files: []string{changed}, Total: 1}); err != nil {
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
	handoff, err := json.Marshal(workflow.Handoff{Summary: "Changed " + changed + " with tests.",
		Report: "Made the change this step asked for and checked it with the tests.",
		Docs:   []string{}, OpenQuestions: []string{}, DocsNotApplicable: "demo run, no user-facing documentation"})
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
		"# Run report",
		"",
		"The agent implemented the change in `" + a.Repository + "`.",
		"",
		"- Changed: `" + demoChangedFile(a) + "`",
		"- Head: `" + head[:12] + "`",
		"- Tests: passed",
		"",
	}, "\n")
	csv := "file,change,lines\n" + demoChangedFile(a) + ",modified,12\n"
	return []demoFile{{"demo-report.md", []byte(report)}, {"changed-files.csv", []byte(csv)}}
}

// recheckPassedCI stands in for the CI reconciler (off in demo mode, KIN-184): every so often it checks again the
// open pull requests whose CI already passed — seeded ones included — so a merge the Owner approves in the Approval
// Center goes through. A check of a passed head changes nothing until the merge gate lets it merge; heads whose CI
// never passed (a seeded "CI running") are left alone, so the dataset stays as seeded.
func (r *demoPlayer) recheckPassedCI(ctx context.Context) error {
	now := time.Now()
	if r.wf.ChangeSets == nil || now.Sub(r.lastRecheck) < max(r.pace, time.Second) {
		return nil
	}
	r.lastRecheck = now
	arts, err := r.wf.ChangeSets.VerifyingArtifacts(ctx, 100)
	if err != nil {
		return err
	}
	// One check per head and 5 s window (a repeated key dedupes in the outbox): an approved merge goes through within
	// seconds, and a demo left running adds at most a dozen delivered rows a minute per waiting pull request.
	window := strconv.FormatInt(now.Unix()/5, 36)
	for _, a := range arts {
		if a.State != workflow.ArtifactOpen || a.Merge == workflow.MergeMerged || a.CI != workflow.CIPassed ||
			a.CIHeadSHA != a.HeadSHA {
			continue
		}
		r.gh.setCI(a.HeadSHA, workflowapp.CIStatus{State: workflow.CIPassed})
		err := r.wf.Tx.InTx(ctx, func(ctx context.Context) error {
			_, err := r.wf.CIEvent(ctx, a.Repository, a.Branch, a.HeadSHA, "demo-recheck-"+window)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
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

// demoChatAnswer is what the demo runner answers every task chat question with (KIN-421): Markdown with a list and a
// code block, as a CLI would write it. Untrusted text to the UI like any answer.
const demoChatAnswer = "This is the demo agent: in a real installation an AI CLI on one of your machines reads the task, " +
	"its plan, steps, logs and pull requests, and answers here. It never changes code while it answers.\n\n" +
	"What it can tell you:\n\n- **Why** a step was done the way it was\n- **How** a part of the change works\n" +
	"- **What is left** before the task is done\n\nFor example, the command that checks the change:\n\n" +
	"```sh\nmake lint test build\n```\n"

// demoChatThinking is the thinking shown folded over the demo answer while it is written.
const demoChatThinking = "Reading the task, its plan and the latest step's report.\nPutting the answer together."

// answerChats hands the task chat's QUEUED turns to the demo runner (the scheduler is off in demo mode) and plays each
// one it is given: the answer is written a few words at a time through the live answer window, then the turn completes.
func (r *demoPlayer) answerChats(ctx context.Context) error {
	if err := r.wf.ScheduleChats(ctx); err != nil {
		return err
	}
	var errs []error
	for _, a := range r.disp.take() {
		if a.Role != workflowapp.RoleChat {
			if err := r.play(ctx, a); err != nil && ctx.Err() == nil && !errors.Is(err, runners.ErrStaleAttempt) &&
				!errors.Is(err, runners.ErrEventRejected) {
				errs = append(errs, err)
			}
			continue
		}
		if r.chats == nil {
			r.playChat(ctx, a)
			continue
		}
		r.chats.Go(func() { r.playChat(ctx, a) })
	}
	return errors.Join(errs...)
}

// playChat streams demoChatAnswer for one turn and completes it; a turn cancelled meanwhile refuses the next piece
// and the rest is dropped.
func (r *demoPlayer) playChat(ctx context.Context, a workflowapp.Assignment) {
	runner := r.disp.runner
	live, _ := r.wf.Answers.(workflowThinking)
	step := min(max(r.pace/10, 20*time.Millisecond), 400*time.Millisecond)
	pause := func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(step):
			return true
		}
	}
	if live.live != nil {
		for _, line := range strings.SplitAfter(demoChatThinking, "\n") {
			if err := live.live.Add(ctx, runner, protocol.Thinking{Step: a.StepID, Fence: a.Fence, Text: line}); err != nil {
				return // no longer this runner's turn
			}
			if !pause() {
				return
			}
		}
		words := strings.SplitAfter(demoChatAnswer, " ")
		for i := 0; i < len(words); i += 4 {
			piece := strings.Join(words[i:min(i+4, len(words))], "")
			if err := live.live.AddAnswer(ctx, runner, protocol.Answer{Step: a.StepID, Fence: a.Fence, Text: piece}); err != nil {
				return
			}
			if !pause() {
				return
			}
		}
		defer live.live.End(runner, a.StepID, a.Fence)
	} else if !pause() {
		return
	}
	rep := workflow.AgentReport{Model: "claude-opus-4-5", Result: demoChatAnswer,
		Usage: workflow.AgentUsage{InputTokens: 4200, OutputTokens: 180, CostUSD: 0.0213, Turns: 1}}
	if err := r.wf.CompleteChatAttempt(ctx, a.StepID, runner, a.Fence, rep); err != nil && ctx.Err() == nil &&
		!errors.Is(err, workflow.ErrStaleFence) {
		r.logger.Warn("demo runner chat answer", "step", a.StepID, "err", err)
	}
}
