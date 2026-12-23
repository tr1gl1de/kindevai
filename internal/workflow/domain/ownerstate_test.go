package domain

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// KIN-627: testdata/owner_states.json is the one table of the owner's states (KIN-590): every server state and wait
// reason, held by nothing, by something that ends by itself and by a person. web/src/features/tasks/ownerState.test.ts
// reads the same file, so the server's filter and the browser's badge cannot disagree. Change the table, OwnerStateOf
// and ownerState.ts together.
func TestOwnerStateContract(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/owner_states.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Rows []struct {
			State                TaskState
			Reason               WaitReason
			None, System, Person OwnerState
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	reasons := []WaitReason{"", WaitRunner, WaitNetwork, WaitApproval, WaitCLILimit, WaitAgent, WaitCI, WaitDecision}
	seen := map[string]bool{}
	for _, r := range table.Rows {
		seen[string(r.State)+"/"+string(r.Reason)] = true
		for _, c := range []struct {
			name string
			hold Hold
			want OwnerState
		}{{"none", HoldNone, r.None}, {"system", HoldSystem, r.System}, {"person", HoldPerson, r.Person}} {
			if got := OwnerStateOf(r.State, r.Reason, c.hold); got != c.want {
				t.Errorf("%s reason %q held by %s: %s, want %s", r.State, r.Reason, c.name, got, c.want)
			}
			if !slices.Contains(AllOwnerStates, c.want) {
				t.Errorf("unknown owner state %q", c.want)
			}
		}
	}
	for _, s := range AllTaskStates {
		for _, r := range reasons {
			if !seen[string(s)+"/"+string(r)] {
				t.Errorf("the table lacks %s with reason %q", s, r)
			}
		}
	}
}

// The states a group may hold cover every combination: the list reads only those.
func TestOwnerStateServerStates(t *testing.T) {
	t.Parallel()
	for _, s := range AllTaskStates {
		for _, hold := range []Hold{HoldNone, HoldSystem, HoldPerson} {
			for _, r := range []WaitReason{"", WaitRunner, WaitApproval} {
				if g := OwnerStateOf(s, r, hold); !slices.Contains(g.TaskStates(), s) {
					t.Errorf("%s may be %s, but the group does not read it", s, g)
				}
			}
		}
	}
}
