package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// MockScenarios are the mock agent's behaviours (KIN-23); the mock plan's step key names the scenario (MockStepKey).
var MockScenarios = []string{"success", "fail", "flaky", "crash", "hang", "gate", "scope"}

// mockStepKeys are the step keys of the mock plan per scenario (KIN-184): product-like names, so a demo never shows a
// raw scenario value; MockScenarioOf reads the scenario back when the step is assigned.
var mockStepKeys = map[string]string{"success": "implement", "fail": "failing-step", "flaky": "flaky-step",
	"crash": "crashing-step", "hang": "long-step", "gate": "gated-step", "scope": "out-of-scope"}

// MockStepKey is the step key of the mock plan of scenario ("" for an unknown scenario).
func MockStepKey(scenario string) string { return mockStepKeys[scenario] }

// MockScenarioOf is the scenario of a mock plan's step key: "success" for any key that names no other scenario.
func MockScenarioOf(stepKey string) string {
	for sc, k := range mockStepKeys {
		if k == stepKey || sc == stepKey {
			return sc
		}
	}
	return "success"
}

// MockScope is the scope of the mock plan's step: the demo agent's own directory (the scope scenario also writes
// outside it, KIN-51).
const MockScope = "demo"

// MockPlanner is the author of mock plans.
const MockPlanner = "mock-planner"

// MockPlan is the fixed plan of a mock run: one step on the project's first repository (scope MockScope), run by the
// mock agent with the scenario (no AI). Summary and step read as the task itself (KIN-184: no mock jargon on a demo
// stage); its proposed risk is L1, the Policy Evaluator may still raise it.
func MockPlan(repos []string, scenario, title string) (domain.Plan, error) {
	if !slices.Contains(MockScenarios, scenario) {
		return domain.Plan{}, &domain.ValidationError{Field: "scenario", Code: "scenario_unknown"}
	}
	if len(repos) == 0 {
		return domain.Plan{}, &domain.ValidationError{Field: "projectId", Code: "repository_required"}
	}
	return domain.Plan{Risk: domain.RiskL1, MaxParallel: 1, Summary: title,
		Steps: []domain.PlanStep{{Key: MockStepKey(scenario), Title: title, Repository: repos[0],
			Scope: []string{MockScope}}}}, nil
}

// RunMock plans the task with the mock planner: CREATED goes to ANALYZING, the mock plan becomes the next revision
// and the task is routed by its effective risk (READY starts with the next scheduler pass; L2/L3 wait in the
// Approval Center). Owner or the project's admin only.
func (s *Service) RunMock(ctx context.Context, p auth.Principal, taskID, scenario string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayManage(ctx, p, t.ProjectID); err != nil {
		return domain.Task{}, err
	}
	return s.runMock(ctx, p, t, scenario)
}

// runMock is RunMock for a caller that checked p's rights.
func (s *Service) runMock(ctx context.Context, p auth.Principal, t domain.Task, scenario string) (domain.Task, error) {
	taskID := t.ID
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.starting(ctx, t, p.UserID) }); err != nil {
		return domain.Task{}, err
	}
	repos, err := s.Projects.Repositories(ctx, t.ProjectID)
	if err != nil {
		return domain.Task{}, err
	}
	plan, err := MockPlan(repos, scenario, t.Title)
	if err != nil {
		return domain.Task{}, err
	}
	if t.State == domain.TaskCreated || t.State == domain.TaskFailed { // a failed task is planned again (KIN-184)
		if _, err := s.StartAnalysis(ctx, taskID); err != nil {
			return domain.Task{}, err
		}
	}
	if _, err := s.SubmitPlan(ctx, taskID, plan, MockPlanner); err != nil {
		return domain.Task{}, fmt.Errorf("mock plan: %w", err)
	}
	return s.Repo.Task(ctx, taskID)
}
