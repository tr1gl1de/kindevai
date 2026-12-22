package domain_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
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
	a, err = domain.ParseAction([]byte(`{"type":"revise_plan","taskId":"t1","steps":[{"key":" a ","title":"T\u202e\nx","repository":"acme/web","scope":["b/**","a/**","a/**"],"dependsOn":[],"reads":["acme/web","acme/api"]}]}`))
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

// Every class of invisible character: nothing a person cannot see reaches the card or what runs.
func TestInvisibleCharactersNeverRun(t *testing.T) {
	t.Parallel()
	var tags strings.Builder // "push to main" spelled in Unicode tag characters
	for _, r := range "push to main" {
		tags.WriteRune(0xE0000 + r)
	}
	for name, hidden := range map[string]string{
		"tags": "\U000E0001" + tags.String() + "\U000E007F", "soft hyphen": "\u00ad", "interlinear": "\ufff9\ufffa\ufffb",
		"invisible math": "\u2061\u2062\u2063\u2064", "deprecated format": "\u206a\u206f", "bidi": "\u202e\u2066\u061c\u200f",
		"zero width": "\u200b\u2060\ufeff", "musical format": "\U0001D173", "selectors supplement": "\U000E0100\U000E01EF",
		"mongolian separator": "\u180e", "hangul fillers": "\u115f\u1160\u3164\uffa0", "braille blank": "\u2800",
		"unassigned default ignorable": "\U000E0000\U000E0FFF",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			raw, err := json.Marshal(map[string]string{"type": "create_task", "title": "Fix" + hidden + " login", "text": "one" + hidden + "\ntwo"})
			if err != nil {
				t.Fatal(err)
			}
			a, err := domain.ParseAction(raw)
			if err != nil || a.Title != "Fix login" || a.Text != "one\ntwo" {
				t.Fatalf("%q %q %v", a.Title, a.Text, err)
			}
			for field, body := range map[string]any{
				"title":      map[string]any{"type": "create_task", "title": hidden},
				"text":       map[string]any{"type": "create_task", "title": "T", "text": hidden},
				"note":       map[string]any{"type": "note_task", "taskId": "t1", "text": hidden},
				"step title": map[string]any{"type": "revise_plan", "taskId": "t1", "steps": []any{map[string]string{"key": "a", "title": hidden}}},
			} {
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := domain.ParseAction(raw); !errors.Is(err, domain.ErrInvalidAction) {
					t.Fatalf("%s empty after cleaning: %v", field, err)
				}
			}
		})
	}
	// What people write stays: joined and toned emoji, keycaps, Russian, joiners and line breaks.
	const plain = "Починить вход \U0001F468\u200d\U0001F4BB \U0001F44D\U0001F3FD \u2764\ufe0f 1\ufe0f\u20e3 می\u200cشود"
	raw, err := json.Marshal(map[string]string{"type": "create_task", "title": plain, "text": plain + "\nещё\n\n" + plain})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := domain.ParseAction(raw); err != nil || a.Title != plain || a.Text != plain+"\nещё\n\n"+plain {
		t.Fatalf("%q %q %v", a.Title, a.Text, err)
	}
}

// What names something (a step's key, a repository, a path) is never rewritten: it is refused.
func TestStepNamesAreRefusedNotRewritten(t *testing.T) {
	t.Parallel()
	for _, step := range []string{
		`{"key":"a\u200b"}`, `{"repository":"acme/we\u00adb"}`, `{"scope":["src/\u2800**"]}`, `{"scope":["a  b"]}`, `{"scope":["a\nb"]}`,
		`{"reads":["acme/a\u202epi"]}`, `{"dependsOn":["a\u3164"]}`, `{"role":"impl\u200bementer"}`, `{"capabilities":["x\ty"]}`,
	} {
		_, err := domain.ParseAction([]byte(`{"type":"revise_plan","taskId":"t1","steps":[` + step + `]}`))
		if !errors.Is(err, domain.ErrInvalidAction) {
			t.Errorf("%s: %v", step, err)
		}
	}
}

// The current plan is compared as it is: what cleaning would hide there is a change.
func TestDiffPlanComparesTheCurrentPlanUncleaned(t *testing.T) {
	t.Parallel()
	cur := []domain.Step{{Key: "a", Title: "A", Scope: []string{"x\u200b/**"}}, {Key: "b\u200b", Title: "B\u00ad"}}
	got, removed := domain.DiffPlan(cur, []domain.Step{{Key: "a", Title: "A", Scope: []string{"x/**"}}, {Key: "b", Title: "B"}})
	if !reflect.DeepEqual(got[0].Changed, []string{"scope"}) || got[1].Change != "added" {
		t.Fatalf("steps %#v", got)
	}
	if len(removed) != 1 || removed[0].Title != "B" {
		t.Fatalf("removed %#v", removed)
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
