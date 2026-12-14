package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// readSwitch is the Owner's switch per project.
type readSwitch map[string]bool

func (s readSwitch) ReadAccessOf(_ context.Context, projectID string) (bool, error) {
	return s[projectID], nil
}

func reader(c Candidate) Candidate { c.ReadsOthers = true; return c }

// KIN-329: a planner gets the project's other repositories only while the switch is on and its runner can copy them.
func TestPlannerReadsOtherRepositoriesOnlyWhenAllowed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		on     readSwitch
		runner Candidate
		want   []string
	}{
		"allowed":                 {readSwitch{"p1": true}, reader(cliRunner("r1", "claude")), []string{"acme/web", "acme/lib"}},
		"off":                     {readSwitch{}, reader(cliRunner("r1", "claude")), nil},
		"on in another project":   {readSwitch{"p2": true}, reader(cliRunner("r1", "claude")), nil},
		"a runner that cannot":    {readSwitch{"p1": true}, cliRunner("r1", "claude"), nil},
		"nobody knows the switch": {nil, reader(cliRunner("r1", "claude")), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPlannerEnv()
			if tc.on != nil {
				e.svc.ReadAccess = tc.on
			}
			e.svc.Catalog = catalog{"p1": {{Name: "acme/api"}, {Name: "acme/lib"}, {Name: "acme/web", Main: true}}}
			e.pool.set("p1", tc.runner)
			task, err := e.svc.CreateTaskAs(t.Context(), admin, ManualTask{ProjectID: "p1", Title: "Show the order date", Repository: "acme/api"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.StartPlanning(t.Context(), admin, task.ID); err != nil {
				t.Fatal(err)
			}
			a := e.assigned(t)
			if !slices.Equal(a.Reads, tc.want) || strings.Contains(a.Prompt, "Read-only copies") != (tc.want != nil) {
				t.Fatalf("reads %v\n%s", a.Reads, a.Prompt)
			}
		})
	}
}

// KIN-329: the implementer and the reviewer of a step read the repositories the plan names, the push reads none, and
// turning the switch off stops the attempts that start afterwards.
func TestStepsReadWhatThePlanNamesUntilTheSwitchIsOff(t *testing.T) {
	t.Parallel()
	e, _, _ := severalEnv(t)
	on := readSwitch{"p1": true}
	e.svc.ReadAccess = on
	e.pool.set("p1", reader(cliRunner("r1", "claude", "codex")))
	e.schedule(t)
	impl := e.disp.takeAssigned()
	if len(impl) != 1 || impl[0].Repository != "api" || !slices.Equal(impl[0].Reads, []string{"web"}) {
		t.Fatalf("implementer: %+v", impl)
	}
	runAssigned(t, e.schedEnv, impl[0].TaskID, "api", "r1", `{"summary":"did api"}`, nil, domain.WorkChanges{BaseSHA: "b0", HeadSHA: "h", Files: []string{"a.go"}, Total: 1})
	e.schedule(t)
	review := e.disp.takeAssigned()
	if len(review) != 1 || review[0].Role != domain.StepRoleReviewer || !slices.Equal(review[0].Reads, []string{"web"}) {
		t.Fatalf("reviewer: %+v", review)
	}
	runAssigned(t, e.schedEnv, impl[0].TaskID, "api", "r1", approve, nil, domain.WorkChanges{BaseSHA: "b0", HeadSHA: "h", Files: []string{"a.go"}, Total: 1})
	e.schedule(t)
	push := e.disp.takeAssigned()
	if len(push) != 1 || push[0].Role != domain.StepRolePublisher || push[0].Reads != nil {
		t.Fatalf("push: %+v", push)
	}
	if err := e.push(t, push[0], domain.Push{Repository: "api", Branch: domain.WorkBranchPrefix + push[0].TaskID + "--" + push[0].StepID, HeadSHA: "h"}); err != nil {
		t.Fatal(err)
	}
	on["p1"] = false
	e.schedule(t)
	next := e.disp.takeAssigned()
	if len(next) != 1 || next[0].Repository != "web" || next[0].Reads != nil || !strings.Contains(next[0].Prompt, "are not checked out here") {
		t.Fatalf("after the switch was turned off: %+v", next)
	}
}
