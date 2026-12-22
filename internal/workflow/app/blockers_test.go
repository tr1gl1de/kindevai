package app

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type blockerStore struct {
	state       BlockerState
	failedSince time.Time
	projects    []string
}

func (b *blockerStore) BlockerState(_ context.Context, projectIDs []string, failedSince time.Time) (BlockerState, error) {
	b.projects, b.failedSince = projectIDs, failedSince
	return b.state, nil
}

type pendingList []PendingApproval

func (p pendingList) PendingApprovals(context.Context, []string) ([]PendingApproval, error) {
	return p, nil
}

type loadRepo struct {
	Repository
	held map[string]int
}

func (h loadRepo) HeldSteps(context.Context) (map[string]int, error) { return h.held, nil }

// Every workflow blocker of RFC KIN-A-34 §4 comes from its own source record, with its since (KIN-244 criteria 1, 2).
func TestTaskBlockersByKind(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	created, blocked, requested := now.Add(-5*time.Hour), now.Add(-2*time.Hour), now.Add(-3*time.Hour)
	ended, retry := now.Add(-time.Minute), now.Add(30*time.Minute)
	runners := []QueueRunner{{ID: "r1", Name: "secret-host", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1},
		{ID: "r2", Availability: RunnerOffline, ProjectIDs: []string{"p1", "offline"}},
		{ID: "r3", Availability: RunnerDisabled, ProjectIDs: []string{"p1", "disabled"}}}

	task := func(state domain.TaskState) domain.Task {
		return domain.Task{ID: "t1", ProjectID: "p1", Title: "T", State: state, PlanRevision: 2, CreatedAt: created,
			UpdatedAt: blocked}
	}
	blockedOn := func(code domain.WaitReason, detail string, from domain.TaskState) domain.Task {
		x := task(domain.TaskBlocked)
		x.BlockReason, x.Reason, x.BlockedFrom, x.BlockedAt = code, domain.Reason{Code: code, Detail: detail}, from, blocked
		return x
	}
	in := func(x domain.Task, project string) domain.Task { x.ProjectID = project; return x }
	waiting := func(code domain.WaitReason, edit func(*domain.Step)) []BlockedStep {
		s := domain.Step{ID: "s1", Key: "api", Title: "API", State: domain.StepWaiting, WaitReason: code}
		if edit != nil {
			edit(&s)
		}
		return []BlockedStep{{TaskID: "t1", Started: created, Step: s}}
	}
	held := func(s *domain.Step) {
		s.Attempts = []domain.Attempt{{State: domain.AttemptCancelled, FinishedAt: &ended}}
	}
	planning := func(edit func(*domain.PlanningRun)) []domain.PlanningRun {
		r := domain.PlanningRun{ID: "pr1", TaskID: "t1", Kind: domain.PlanningKindPlan, State: domain.PlanningQueued,
			Agent: "codex", CreatedAt: requested}
		edit(&r)
		return []domain.PlanningRun{r}
	}
	artifact := func(edit func(*domain.GitArtifact)) []domain.GitArtifact {
		a := domain.GitArtifact{TaskID: "t1", Repository: "api", Branch: "b", HeadSHA: "h1", CIHeadSHA: "h1",
			State: domain.ArtifactOpen, UpdatedAt: ended}
		edit(&a)
		return []domain.GitArtifact{a}
	}
	exec := func(code domain.WaitReason, detail string) domain.Task {
		return blockedOn(code, detail, domain.TaskRunning)
	}
	networkRetry := ended.Add(domain.NetworkRetryDelay)

	for name, tc := range map[string]struct {
		task      domain.Task
		steps     []BlockedStep
		planning  []domain.PlanningRun
		artifacts []domain.GitArtifact
		pending   []PendingApproval
		held      map[string]int
		want      *TaskBlocker // Kind, ApprovalID, RunnerID, Since, RetryAt, NeedsOwner, Agent; nil: none
	}{
		"plan approval": {task: task(domain.TaskAwaitingApproval), pending: []PendingApproval{
			{ID: "old", TaskID: "t1", Revision: 1, RequestedAt: created}, {ID: "m", TaskID: "t1", Revision: 2, Merge: true},
			{ID: "a1", TaskID: "t1", Revision: 2, RequestedAt: requested}},
			want: &TaskBlocker{Kind: BlockerApprovalPlan, ApprovalID: "a1", Since: requested}},
		"scope approval": {task: task(domain.TaskRunning), steps: waiting(domain.WaitApproval, held),
			pending: []PendingApproval{{ID: "a2", TaskID: "t1", Revision: 2, StepID: "s1", RequestedAt: requested}},
			want:    &TaskBlocker{Kind: BlockerApprovalScope, ApprovalID: "a2", Since: requested}},
		"merge approval counts from the verification": {task: task(domain.TaskVerifying), pending: []PendingApproval{
			{ID: "a3", TaskID: "t1", Revision: 2, Merge: true, RequestedAt: requested}},
			want: &TaskBlocker{Kind: BlockerApprovalMerge, ApprovalID: "a3", Since: blocked}},
		"verifying is progress": {task: task(domain.TaskVerifying)},
		"pull request failed": {task: task(domain.TaskVerifying),
			artifacts: artifact(func(a *domain.GitArtifact) { a.State = domain.ArtifactFailed }),
			want:      &TaskBlocker{Kind: BlockerPRFailed, Since: ended}},
		"CI failing": {task: blockedOn(domain.WaitCI, "red", domain.TaskVerifying),
			artifacts: artifact(func(a *domain.GitArtifact) { a.CI = domain.CIFailed }),
			want:      &TaskBlocker{Kind: BlockerCIFailing, Since: blocked}},
		"no CI checks": {task: blockedOn(domain.WaitCI, "none", domain.TaskVerifying),
			artifacts: artifact(func(a *domain.GitArtifact) { a.CI, a.NoChecksSince = domain.CIPending, created }),
			want:      &TaskBlocker{Kind: BlockerCINoChecks, Since: blocked}},
		"merge failed": {task: blockedOn(domain.WaitCI, "conflict", domain.TaskVerifying),
			artifacts: artifact(func(a *domain.GitArtifact) { a.CI, a.Merge = domain.CIPassed, domain.MergeFailed }),
			want:      &TaskBlocker{Kind: BlockerMergeFailed, Since: blocked}},
		"runner offline": {task: in(exec(domain.WaitRunner, DetailNoRunner), "offline"), steps: waiting(domain.WaitRunner, nil),
			want: &TaskBlocker{Kind: BlockerRunnerOffline, Since: blocked}},
		"runner disabled": {task: in(exec(domain.WaitRunner, DetailNoRunner), "disabled"), steps: waiting(domain.WaitRunner, nil),
			want: &TaskBlocker{Kind: BlockerRunnerDisabled, Since: blocked}},
		"pinned runner offline": {task: exec(domain.WaitRunner, "waiting for runner r2"),
			steps: waiting(domain.WaitRunner, func(s *domain.Step) { s.PinnedRunner = "r2" }),
			want:  &TaskBlocker{Kind: BlockerPinnedRunnerOffline, RunnerID: "r2", Since: blocked}},
		"pinned runner disabled": {task: exec(domain.WaitRunner, "waiting for runner r3"),
			steps: waiting(domain.WaitRunner, func(s *domain.Step) { s.PinnedRunner = "r3" }),
			want:  &TaskBlocker{Kind: BlockerPinnedRunnerDisabled, RunnerID: "r3", Since: blocked}},
		"no compatible runner": {task: exec(domain.WaitRunner, DetailNoRunner), steps: waiting(domain.WaitRunner, nil),
			want: &TaskBlocker{Kind: BlockerNoRunner, Since: blocked}},
		"runners at limit": {task: exec(domain.WaitRunner, domain.DetailRunnersAtLimit), steps: waiting(domain.WaitRunner, nil),
			want: &TaskBlocker{Kind: BlockerRunnersAtLimit, Since: blocked}},
		"a running task's step waits for a busy runner": {task: task(domain.TaskRunning), steps: waiting(domain.WaitRunner, nil),
			held: map[string]int{"r1": 1}, want: &TaskBlocker{Kind: BlockerRunnersAtLimit, Since: created}},
		"runner lost": {task: exec(domain.WaitRunner, DetailRunnerLost),
			steps: waiting(domain.WaitRunner, func(s *domain.Step) {
				s.RunnerID, s.Attempts = "r2", []domain.Attempt{{State: domain.AttemptUnknown}}
			}), want: &TaskBlocker{Kind: BlockerRunnerLost, RunnerID: "r2", Since: blocked}},
		"CLI limit": {task: exec(domain.WaitCLILimit, "limit"),
			steps: waiting(domain.WaitCLILimit, func(s *domain.Step) { s.Agent, s.WaitUntil = "codex", &retry }),
			want:  &TaskBlocker{Kind: BlockerCLILimit, Agent: "codex", RetryAt: &retry, Since: blocked}},
		"CLI logged out": {task: exec(domain.WaitCLILimit, "logged out (waiting for the Owner: log the CLI in)"),
			steps: waiting(domain.WaitCLILimit, func(s *domain.Step) { s.Agent, s.WaitUntil = "codex", &retry }),
			want:  &TaskBlocker{Kind: BlockerCLILimit, Agent: "codex", NeedsOwner: true, Since: blocked}},
		"no AI CLI": {task: exec(domain.WaitAgent, DetailNoAgent), steps: waiting(domain.WaitAgent, nil),
			want: &TaskBlocker{Kind: BlockerAgentUnavailable, Since: blocked}},
		"network": {task: task(domain.TaskRunning), steps: waiting(domain.WaitNetwork, func(s *domain.Step) { held(s); s.NetworkHolds = 1 }),
			want: &TaskBlocker{Kind: BlockerNetwork, RetryAt: &networkRetry, Since: ended}},
		"planner queued": {task: task(domain.TaskAnalyzing), planning: planning(func(*domain.PlanningRun) {}),
			want: &TaskBlocker{Kind: BlockerPlanningQueued, Since: requested}},
		"planner context": {task: task(domain.TaskAnalyzing), planning: planning(func(r *domain.PlanningRun) { r.State = domain.PlanningPreparing }),
			want: &TaskBlocker{Kind: BlockerPlanningQueued, Since: requested}},
		"planner waits for a busy runner": {task: blockedOn(domain.WaitRunner, domain.DetailRunnersAtLimit, domain.TaskAnalyzing),
			planning: planning(func(r *domain.PlanningRun) {
				r.WaitReason, r.WaitDetail = domain.WaitRunner, domain.DetailRunnersAtLimit
			}), want: &TaskBlocker{Kind: BlockerPlanningQueued, Since: blocked}},
		"planner without a runner": {task: in(blockedOn(domain.WaitRunner, DetailNoRunner, domain.TaskAnalyzing), "offline"),
			planning: planning(func(r *domain.PlanningRun) { r.WaitReason, r.WaitDetail = domain.WaitRunner, DetailNoRunner }),
			want:     &TaskBlocker{Kind: BlockerRunnerOffline, Agent: "codex", Since: blocked}},
		"planner runs":  {task: task(domain.TaskAnalyzing), planning: planning(func(r *domain.PlanningRun) { r.State = domain.PlanningRunning })},
		"plan rejected": {task: task(domain.TaskAnalyzing), want: &TaskBlocker{Kind: BlockerPlanNeeded, Since: blocked}},
		"failed":        {task: task(domain.TaskFailed), want: &TaskBlocker{Kind: BlockerFailed, Since: blocked}},
		"review findings": {task: task(domain.TaskFailed), steps: []BlockedStep{{TaskID: "t1", Step: domain.Step{ID: "s1", Key: "api",
			State: domain.StepFailed, Review: true, Phase: domain.PhaseReview, Round: domain.MaxFixRounds,
			Attempts: []domain.Attempt{{State: domain.AttemptSucceeded}}}}},
			want: &TaskBlocker{Kind: BlockerReviewFindings, Since: blocked}},
		"a crashed last review is a failure": {task: task(domain.TaskFailed), steps: []BlockedStep{{TaskID: "t1", Step: domain.Step{ID: "s1",
			State: domain.StepFailed, Review: true, Phase: domain.PhaseReview, Round: domain.MaxFixRounds,
			Attempts: []domain.Attempt{{State: domain.AttemptFailed}}}}},
			want: &TaskBlocker{Kind: BlockerFailed, Since: blocked}},
		"blocked without a waiting step": {task: exec(domain.WaitAgent, DetailNoAgent),
			want: &TaskBlocker{Kind: BlockerAgentUnavailable, Since: blocked}},
		"blocked without a recorded time": {task: func() domain.Task {
			x := exec(domain.WaitAgent, DetailNoAgent)
			x.BlockedAt, x.UpdatedAt = time.Time{}, requested
			return x
		}(), want: &TaskBlocker{Kind: BlockerAgentUnavailable, Since: requested}},
		"running": {task: task(domain.TaskRunning)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &blockerStore{state: BlockerState{Tasks: []domain.Task{tc.task}, Steps: tc.steps, Planning: tc.planning,
				Artifacts: tc.artifacts}}
			b := &TaskBlockers{Service: &Service{Repo: loadRepo{held: tc.held}, Now: func() time.Time { return now }},
				Repo: store, Runners: fakeDirectory(runners), Approvals: pendingList(tc.pending)}
			got, err := b.Blockers(t.Context(), []string{tc.task.ProjectID})
			if err != nil {
				t.Fatal(err)
			}
			if !store.failedSince.Equal(now.Add(-domain.FailedBlockerAge)) {
				t.Errorf("failures since %s", store.failedSince)
			}
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("blockers %+v, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("%d blockers, want one %s: %+v", len(got), tc.want.Kind, got)
			}
			show := func(b TaskBlocker) string {
				at := "-"
				if b.RetryAt != nil {
					at = b.RetryAt.String()
				}
				return fmt.Sprintf("%s approval=%q runner=%q agent=%q since=%s retry=%s owner=%t", b.Kind, b.ApprovalID, b.RunnerID,
					b.Agent, b.Since, at, b.NeedsOwner)
			}
			if g, w := show(got[0]), show(*tc.want); g != w {
				t.Fatalf("got  %s\nwant %s", g, w)
			}
			if got[0].Task.ID != "t1" || !got[0].Planned || got[0].ID == "" {
				t.Fatalf("blocker %+v", got[0])
			}
		})
	}
}

// Steps held by the same thing are one blocker, different things are several.
func TestTaskBlockersMergeSteps(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	step := func(id string, code domain.WaitReason) BlockedStep {
		return BlockedStep{TaskID: "t1", Started: now, Step: domain.Step{ID: id, Key: id, State: domain.StepWaiting, WaitReason: code}}
	}
	store := &blockerStore{state: BlockerState{Tasks: []domain.Task{{ID: "t1", ProjectID: "p1", State: domain.TaskRunning}},
		Steps: []BlockedStep{step("a", domain.WaitAgent), step("b", domain.WaitAgent), step("c", domain.WaitNetwork)}}}
	b := &TaskBlockers{Service: &Service{Repo: loadRepo{}, Now: func() time.Time { return now }}, Repo: store,
		Runners: fakeDirectory(nil), Approvals: pendingList(nil)}
	got, err := b.Blockers(t.Context(), []string{"p1"})
	if err != nil || len(got) != 2 || got[0].Kind != BlockerAgentUnavailable || got[0].StepKey != "a" || got[1].Kind != BlockerNetwork {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := b.Blockers(t.Context(), nil); err != nil || got != nil {
		t.Fatalf("no projects: %+v %v", got, err)
	}
}

// The details routing writes for a hold only the Owner lifts are recognised.
func TestReasonNeedsOwner(t *testing.T) {
	t.Parallel()
	cands := []Candidate{{ID: "r1", Tools: []string{"codex"}, DiskHeavyAllowed: true}}
	chain := []domain.AgentChoice{{Agent: "codex"}}
	for owner, h := range map[bool]domain.Cooling{true: {NeedsOwner: true}, false: {Until: time.Unix(1000, 0)}} {
		_, _, r, ok := domain.PickRoute(cands, nil, nil, chain, func(string, string) (domain.Cooling, bool) { return h, true }, nil)
		if ok || r.Code != domain.WaitCLILimit || r.NeedsOwner() != owner {
			t.Errorf("owner %t: %+v", owner, r)
		}
	}
}

// KIN-568: an agent's question is its own blocker, the Owner's to answer, whatever the machines are doing; its text is
// untrusted, so it arrives bounded and without control characters.
func TestTaskBlockersDecision(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	full := QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1}
	off := QueueRunner{ID: "r1", Availability: RunnerDisabled, ProjectIDs: []string{"p1"}, MaxParallel: 1}
	long := "Which\x00 database?\n\n\x1b[31m" + strings.Repeat("я", 300)
	for name, tc := range map[string]struct {
		state  domain.TaskState
		runner QueueRunner
	}{
		"full runners": {domain.TaskRunning, full}, "disabled runners": {domain.TaskRunning, off},
		"blocked task, disabled runners": {domain.TaskBlocked, off},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			task := domain.Task{ID: "t1", ProjectID: "p1", State: tc.state, CreatedAt: now, UpdatedAt: now}
			if tc.state == domain.TaskBlocked {
				task.BlockReason, task.Reason = domain.WaitDecision, domain.Reason{Code: domain.WaitDecision}
				task.BlockedFrom, task.BlockedAt = domain.TaskRunning, now
			}
			store := &blockerStore{state: BlockerState{Tasks: []domain.Task{task}, Questions: map[string]string{"s1": long},
				Steps: []BlockedStep{{TaskID: "t1", Started: now, Step: domain.Step{ID: "s1", Key: "api",
					State: domain.StepWaiting, WaitReason: domain.WaitDecision, PinnedRunner: "r1"}}}}}
			b := &TaskBlockers{Service: &Service{Repo: loadRepo{held: map[string]int{"r1": 1}}, Now: func() time.Time { return now }},
				Repo: store, Runners: fakeDirectory{tc.runner}, Approvals: pendingList(nil)}
			got, err := b.Blockers(t.Context(), []string{"p1"})
			if err != nil || len(got) != 1 {
				t.Fatalf("%+v %v", got, err)
			}
			x := got[0]
			if x.Kind != BlockerDecision || !x.NeedsOwner || x.MissingTools != nil || x.LackingRunners != nil {
				t.Fatalf("blocker %+v", x)
			}
			if !strings.HasPrefix(x.Detail, "Which database? [31mяя") || utf8.RuneCountInString(x.Detail) != 200 ||
				strings.ContainsFunc(x.Detail, unicode.IsControl) {
				t.Fatalf("question %d %q", utf8.RuneCountInString(x.Detail), x.Detail)
			}
		})
	}
}
