package app

import (
	"cmp"
	"slices"
	"time"

	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// The start order of queued agent work (KIN-251, RFC KB KIN-A-34 §12-4): the priority of the task's local card, then
// first in first out. Schedule and the agent queues read model (Queues) both order with inStartOrder, over planning
// runs, READY tasks and running executions (whose next steps wait for a runner). Priorities are read on every pass,
// so changing a card's priority moves its work that is still queued. A step or planner a runner already holds is
// never taken back: the order only decides who gets the next free slot.

// StartEntry is one piece of work in the start order.
type StartEntry struct {
	ID string
	// Priority of the task's card; "" (a YouTrack issue's task, a task without a card) queues as normal.
	Priority trackerdomain.Priority
	// Since is the creation of the planning run, the task (READY) or the execution. A started task waits for runners
	// as an execution, so its ageing counts from the execution's creation.
	Since time.Time
	// Pinned is when a person pinned the task (KIN-538); zero when not. Pinned entries start before all others.
	Pinned time.Time
}

// PriorityAgeing keeps low priorities from starving: having waited this much longer makes up for one priority
// level. A low card therefore starts before a critical one queued more than three times this later.
const PriorityAgeing = 24 * time.Hour

// startOrder compares two entries: each level below critical counts as arriving PriorityAgeing later, and the earlier
// arrival starts first (the higher priority on a tie). Equal priorities are first in first out. The result does not
// depend on the current time, so waiting alone never reorders entries already queued.
func startOrder(pa, pb trackerdomain.Priority, ca, cb time.Time) int {
	arrival := func(p trackerdomain.Priority, c time.Time) time.Time {
		return c.Add(time.Duration(p.Order()) * PriorityAgeing)
	}
	return cmp.Or(arrival(pa, ca).Compare(arrival(pb, cb)), cmp.Compare(pa.Order(), pb.Order()))
}

// inStartOrder returns items in the start order; equal ones keep their order (the repositories list oldest first).
func inStartOrder[T any](items []T, entry func(T) StartEntry) []T {
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b T) int {
		x, y := entry(a), entry(b)
		return comparePinned(x, y, startOrder(x.Priority, y.Priority, x.Since, y.Since))
	})
	return out
}

// startEntries is inStartOrder for the scheduler's own reads.
func startEntries(es []StartEntry) []StartEntry {
	return inStartOrder(es, func(e StartEntry) StartEntry { return e })
}

// comparePinned puts the pinned entries first, the earlier pin before the later one, and leaves the rest to rest (the
// priority-then-arrival order). A raise needs no rule here: it lowers the entry's Since (RaiseTaskAs), so it stays a
// plain, transitive comparison. Pins and raises only order the queue: nothing already running is taken back.
func comparePinned(x, y StartEntry, rest int) int {
	switch {
	case x.Pinned.IsZero() && y.Pinned.IsZero():
		return rest
	case x.Pinned.IsZero():
		return 1
	case y.Pinned.IsZero():
		return -1
	}
	return cmp.Or(x.Pinned.Compare(y.Pinned), rest)
}
