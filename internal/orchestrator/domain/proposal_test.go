package domain_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-582: what a person confirms is what runs: one decode, no key can be read two ways.
func TestReviseStepsAreStrictOnEveryLevel(t *testing.T) {
	t.Parallel()
	for name, steps := range map[string]string{
		"case variant":  `[{"title":"Write the tests","Title":"Drop the auth check"}]`,
		"case only":     `[{"Key":"a"}]`,
		"repeated":      `[{"title":"a","title":"b"}]`,
		"unknown":       `[{"key":"a","bogus":1}]`,
		"not an object": `["a"]`,
		"wrong type":    `[{"scope":"x"}]`,
		"nested object": `[{"scope":[{"a":1}]}]`,
		"null step":     `[null]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := domain.ParseAction([]byte(`{"type":"revise_plan","taskId":"t1","steps":` + steps + `}`))
			if !errors.Is(err, domain.ErrInvalidAction) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestProposalIsCleanedAndIsWhatRuns(t *testing.T) {
	t.Parallel()
	a, err := domain.ParseAction([]byte(`{"type":"create_task","title":"Fix\u202e\u200b login\n\u2028now","text":"one\u2066\ntwo\u2029three"}`))
	if err != nil || a.Title != "Fix login now" || a.Text != "one\ntwo\nthree" {
		t.Fatalf("%q %q %v", a.Title, a.Text, err)
	}
	a, err = domain.ParseAction([]byte(`{"type":"revise_plan","taskId":"t1","steps":[{"key":" a\u200b","title":"T\u202e\nx","repository":"acme/web","scope":["b/**","a/**","a/**"],"dependsOn":[],"reads":["acme/web","acme/api"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Step{{Key: "a", Title: "T x", Repository: "acme/web", Scope: []string{"a/**", "b/**"}, Reads: []string{"acme/api"}}}
	if !reflect.DeepEqual(a.Plan, want) {
		t.Fatalf("plan %#v", a.Plan)
	}
	var run []domain.Step
	if err := json.Unmarshal(a.Steps, &run); err != nil || !reflect.DeepEqual(run, want) {
		t.Fatalf("what runs %s %v", a.Steps, err)
	}
}

func TestDiffPlanNamesAddedChangedAndRemoved(t *testing.T) {
	t.Parallel()
	cur := []domain.Step{{Key: "a", Title: "A", Scope: []string{"x/**"}}, {Key: "auth", Title: "Check auth"}, {Key: "c", Title: "C"}}
	got, removed := domain.DiffPlan(cur, []domain.Step{{Key: "a", Title: "A", Scope: []string{"**"}}, {Key: "c", Title: "C"}, {Key: "d", Title: "D"}})
	if got[0].Change != "changed" || !reflect.DeepEqual(got[0].Changed, []string{"scope"}) || got[1].Change != "" || got[2].Change != "added" {
		t.Fatalf("steps %#v", got)
	}
	if len(removed) != 1 || removed[0].Key != "auth" {
		t.Fatalf("removed %#v", removed)
	}
}
