package domain

// Relations is what a task's tracker card is linked with, in numbers (KIN-688). The trackers count; this is what the task
// list shows of it.
type Relations struct {
	BlockedBy    int // unfinished cards blocking it
	Blocks       int // unfinished cards it blocks while it is unfinished itself
	Subtasks     int
	SubtasksDone int
	Parent       bool
}
