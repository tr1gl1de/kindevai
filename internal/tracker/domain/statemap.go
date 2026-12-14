package domain

// FirstColumnOf is the first column (by position) of the category: where the agent puts a card whose task changed
// state (RFC KB KIN-A-34 §3.5, KIN-242).
func FirstColumnOf(cols []Column, c Category) (Column, bool) {
	var best Column
	found := false
	for _, col := range cols {
		if col.Category == c && (!found || col.Position < best.Position) {
			best, found = col, true
		}
	}
	return best, found
}
