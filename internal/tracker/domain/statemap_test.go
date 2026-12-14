package domain

import "testing"

// KIN-242 AC: every workflow task state moves the card to the first column of its category by the default state
// map; a cancelled task leaves it; a project override wins.
func TestStateMapMovesCardsForEveryTaskState(t *testing.T) {
	t.Parallel()
	cols := []Column{{ID: "done", Position: 5, Category: CategoryDone}, {ID: "todo", Position: 1, Category: CategoryTodo},
		{ID: "wip2", Position: 3, Category: CategoryInProgress}, {ID: "wip", Position: 2, Category: CategoryInProgress},
		{ID: "review", Position: 4, Category: CategoryReview}, {ID: "blocked", Position: 6, Category: CategoryBlocked},
		{ID: "backlog", Position: 0, Category: CategoryBacklog}}
	for state, want := range map[string]string{
		"CREATED": "todo", "ANALYZING": "wip", "READY": "wip", "AWAITING_APPROVAL": "wip", "RUNNING": "wip",
		"VERIFYING": "review", "BLOCKED": "blocked", "FAILED": "blocked", "COMPLETED": "done", "CANCELLED": "",
	} {
		cat, move := CategoryForTaskState(state, nil)
		if want == "" {
			if move {
				t.Errorf("%s moves the card to %s", state, cat)
			}
			continue
		}
		col, ok := FirstColumnOf(cols, cat)
		if !move || !ok || col.ID != want {
			t.Errorf("%s -> %v %q, want %q", state, move, col.ID, want)
		}
	}
	if cat, _ := CategoryForTaskState("VERIFYING", map[string]Category{"VERIFYING": CategoryInProgress}); cat != CategoryInProgress {
		t.Errorf("override ignored: %s", cat)
	}
	if _, ok := FirstColumnOf(cols[:1], CategoryTodo); ok {
		t.Error("a board without the category has no target")
	}
}
