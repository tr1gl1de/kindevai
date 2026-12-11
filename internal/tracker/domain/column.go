package domain

import (
	"strings"
	"time"
)

// Column of a board. Columns are renamed, reordered, added (at most MaxColumns) and deleted only when empty; the
// category is required. WIPLimit 0 means no limit; exceeding it warns, it does not refuse.
type Column struct {
	ID        string
	ProjectID string
	Name      string
	Position  int
	Category  Category
	WIPLimit  int
	CreatedAt time.Time
}

// Validate checks one column.
func (c Column) Validate() error {
	switch {
	case !singleLine(strings.TrimSpace(c.Name), MaxColumnNameLen):
		return invalid("name", "column_name")
	case !c.Category.Valid():
		return invalid("category", "category")
	case c.WIPLimit < 0:
		return invalid("wipLimit", "wip_limit")
	case c.Position < 0:
		return invalid("position", "position")
	}
	return nil
}

// ValidateColumns checks a whole board: 1..MaxColumns valid columns with distinct positions and at least one done
// column (blocked-by dependencies and the state map need one).
func ValidateColumns(cols []Column) error {
	if len(cols) > MaxColumns {
		return invalid("columns", "too_many_columns")
	}
	positions := make(map[int]bool, len(cols))
	done := false
	for _, c := range cols {
		if err := c.Validate(); err != nil {
			return err
		}
		if positions[c.Position] {
			return invalid("columns", "duplicate_position")
		}
		positions[c.Position] = true
		done = done || c.Category == CategoryDone
	}
	if !done {
		return invalid("columns", "done_column_required")
	}
	return nil
}

// DefaultColumns is a new board (the tracker migration creates the same for existing projects): Backlog, To do,
// In progress, Review, Blocked, Done, one per category.
func DefaultColumns(projectID string, newID func() string, now time.Time) []Column {
	names := map[Category]string{CategoryBacklog: "Backlog", CategoryTodo: "To do", CategoryInProgress: "In progress",
		CategoryReview: "Review", CategoryBlocked: "Blocked", CategoryDone: "Done"}
	cols := make([]Column, len(AllCategories))
	for i, cat := range AllCategories {
		cols[i] = Column{ID: newID(), ProjectID: projectID, Name: names[cat], Position: i, Category: cat, CreatedAt: now}
	}
	return cols
}
