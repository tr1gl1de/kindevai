package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// KIN-329: a step gets what the plan says it reads and what the plan's other steps change, never all of the project.
func TestStepReadsWhatThePlanNeeds(t *testing.T) {
	t.Parallel()
	p := twoRepoPlan()
	if got := p.ReadsOf(p.Steps[2]); !slices.Equal(got, []string{"web"}) {
		t.Errorf("api step: %v", got)
	}
	p.Steps[0].Reads = []string{"lib", "api"}
	if got := p.ReadsOf(p.Steps[0]); !slices.Equal(got, []string{"lib", "api"}) {
		t.Errorf("web step: %v", got)
	}
	one := Plan{Steps: []PlanStep{{Key: "a", Repository: "web"}}}
	if got := one.ReadsOf(one.Steps[0]); got != nil {
		t.Errorf("a plan that needs no other repository: %v", got)
	}
	for i := range MaxReads + 5 {
		one.Steps[0].Reads = append(one.Steps[0].Reads, fmt.Sprint("r", i))
	}
	if got := one.ReadsOf(one.Steps[0]); len(got) != MaxReads {
		t.Errorf("%d repositories", len(got))
	}
	repos := []RepositoryInfo{{Name: "api"}, {Name: "web"}, {Name: "site", Main: true}}
	if got := OtherRepositories(repos, "api"); !slices.Equal(got, []string{"site", "web"}) {
		t.Errorf("planner: %v", got)
	}
}

func TestPlanReadsAreValidatedAndCanonical(t *testing.T) {
	t.Parallel()
	repos := []string{"acme/api", "acme/web", "acme/lib"}
	plan := func(reads ...string) Plan {
		return Plan{Risk: RiskL1, Summary: "s", Steps: []PlanStep{{Key: "web", Title: "Form", Repository: "acme/web", Reads: reads}}}
	}
	bare, _ := plan().Hash()
	if h, _ := plan("acme/web").Hash(); h != bare { // its own repository says nothing
		t.Error("the step's own repository changes the hash")
	}
	a, _ := plan("acme/lib", "acme/api", "acme/lib").CanonicalJSON()
	if !strings.Contains(string(a), `"key":"web","reads":["acme/api","acme/lib"],"repository":"acme/web"`) {
		t.Errorf("canonical: %s", a)
	}
	if err := ValidatePlan(plan("acme/lib", "acme/api"), repos); err != nil {
		t.Error(err)
	}
	var ve *ValidationError
	if err := ValidatePlan(plan("other/secret"), repos); !errors.As(err, &ve) || ve.Field != "steps[0].reads" || ve.Code != "repository_not_in_project" {
		t.Errorf("a repository of another project: %v", err)
	}
	many, names := plan(), slices.Clone(repos)
	for i := range MaxReads + 1 {
		many.Steps[0].Reads = append(many.Steps[0].Reads, fmt.Sprint("acme/r", i))
		names = append(names, fmt.Sprint("acme/r", i))
	}
	if err := ValidatePlan(many, names); !errors.As(err, &ve) || ve.Code != "too_many_repositories" {
		t.Errorf("too many: %v", err)
	}
}

// KIN-329: only a planner that gets the copies is told of them and asked which a step reads; the others' prompts stay.
func TestPromptsSpeakOfCopiesOnlyWhenThereAreSome(t *testing.T) {
	t.Parallel()
	in := plannerInput()
	in.Repositories, in.Start = []RepositoryInfo{{Name: "acme/api"}, {Name: "acme/web", Main: true}}, "acme/web"
	d := DiscussionInput{Task: in.Task, Repositories: in.Repositories, Start: in.Start, Revision: 1, Message: "Why?"}
	p := twoRepoPlan()
	earlier := (&[]Execution{finished(p)}[0]).EarlierSteps(p, p.Steps[0])
	for _, reads := range []bool{false, true} {
		in.Reads, d.Reads = reads, reads
		for name, prompt := range map[string]string{"planner": PlannerPrompt(in), "chat": DiscussionPrompt(d)} {
			if strings.Contains(prompt, "Read-only copies of the other repositories") != reads || strings.Contains(prompt, `"reads":{`) != reads ||
				strings.Contains(prompt, "do not guess their files") == reads {
				t.Errorf("%s, reads %v:\n%s", name, reads, prompt)
			}
		}
		for name, prompt := range map[string]string{
			"step":        StepPrompt(Task{}, p, p.Steps[0], PlanningContext{}, earlier, reads),
			"implementer": ImplementerPrompt(ImplementerInput{Plan: p, Step: p.Steps[0], Earlier: earlier, Reads: reads}),
			"reviewer":    ReviewPrompt(ReviewInput{Plan: p, Step: p.Steps[0], Earlier: earlier, Reads: reads}),
		} {
			if strings.Contains(prompt, "without this work until it is merged") != reads || strings.Contains(prompt, "are not checked out here") == reads {
				t.Errorf("%s, reads %v:\n%s", name, reads, prompt)
			}
		}
	}
	for _, repos := range [][]RepositoryInfo{in.Repositories, in.Repositories[:1]} {
		for _, reads := range []bool{false, true} {
			b := planSchemaFor(repos, reads)
			if !json.Valid(b) || strings.Contains(string(b), `"reads"`) != (reads && len(repos) > 1) || !strings.Contains(string(b), `"role":{"enum"`) {
				t.Errorf("%d repositories, reads %v: %s", len(repos), reads, b)
			}
		}
	}
}
