package domain

import "time"

// Settings is a project's tracker configuration (tracker_settings): its one provider, its key and the counter of
// card numbers. BoardVersion grows on every board change (the board's ETag). The provider switches only while
// the project has no active workflow tasks and without moving data (owner decision §12-3).
type Settings struct {
	ProjectID       string
	Provider        Provider
	Key             Key
	NextSeq         int
	BoardVersion    int64
	AutoRunColumnID string              // "" = no auto-run column
	StateMap        map[string]Category // workflow task state -> category overrides of DefaultStateMap
	UpdatedAt       time.Time
}

// Validate checks the settings.
func (s Settings) Validate() error {
	if !s.Provider.Valid() {
		return invalid("provider", "provider")
	}
	if _, err := ParseKey(string(s.Key)); err != nil {
		return err
	}
	if s.NextSeq < 1 {
		return invalid("nextSeq", "next_seq")
	}
	for state, c := range s.StateMap {
		if _, known := DefaultStateMap[state]; (!known && state != taskCancelled) || !c.Valid() {
			return invalid("stateMap", "state_map")
		}
	}
	return nil
}

// TakeNumber returns the next card number and advances the counter.
func (s *Settings) TakeNumber() int {
	n := s.NextSeq
	s.NextSeq++
	return n
}

const taskCancelled = "CANCELLED"

// DefaultStateMap is where the agent moves a card when its workflow task changes state (RFC §3.5): to the first
// column of the category. A cancelled task leaves its card where it is. Keys are workflow TaskState values.
var DefaultStateMap = map[string]Category{
	"CREATED":           CategoryTodo,
	"ANALYZING":         CategoryInProgress,
	"READY":             CategoryInProgress,
	"AWAITING_APPROVAL": CategoryInProgress,
	"RUNNING":           CategoryInProgress,
	"VERIFYING":         CategoryReview,
	"BLOCKED":           CategoryBlocked,
	"FAILED":            CategoryBlocked,
	"COMPLETED":         CategoryDone,
}

// CategoryForTaskState is the category a card goes to for the task state, with the project's overrides; false:
// leave the card where it is.
func CategoryForTaskState(state string, overrides map[string]Category) (Category, bool) {
	if c, ok := overrides[state]; ok {
		return c, true
	}
	c, ok := DefaultStateMap[state]
	return c, ok
}
