package domain

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStepPromptCarriesTheTaskPlanAndScope(t *testing.T) {
	t.Parallel()
	task := Task{Title: "Fix login", YouTrackIssue: "KIN-7"}
	plan := Plan{Summary: "Repair the session check"}
	step := PlanStep{Key: "api", Title: "Patch the handler", Repository: "acme/app", Scope: []string{"internal/auth/"}}
	p := StepPrompt(task, plan, step, PlanningContext{}, nil, false)
	for _, want := range []string{"Fix login", "KIN-7", "Repair the session check", "Patch the handler", "acme/app", "internal/auth/"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, p)
		}
	}
	plan.Summary = strings.Repeat("é", MaxPromptBytes)
	if p := StepPrompt(task, plan, step, PlanningContext{}, nil, false); len(p) > MaxPromptBytes || !utf8.ValidString(p) || !strings.Contains(p, "Patch the handler") {
		t.Fatalf("bounded prompt is %d bytes", len(p))
	}
}

// KIN-390: every agent that does a step's work ends with a report for the person, in the language of their request.
func TestWorkPromptsAskForAReportForThePerson(t *testing.T) {
	t.Parallel()
	task := Task{Title: "Fix login"}
	step := PlanStep{Key: "api", Title: "Patch", Repository: "acme/app"}
	for name, p := range map[string]string{
		"step":        StepPrompt(task, Plan{}, step, PlanningContext{}, nil, false),
		"implementer": ImplementerPrompt(ImplementerInput{Task: task, Step: step}),
	} {
		for _, want := range []string{`"report"`, "language of the person's request", "does not read code"} {
			if !strings.Contains(p, want) {
				t.Fatalf("%s prompt lacks %q:\n%s", name, want, p)
			}
		}
	}
}
