package domain

import "sort"

// Wave planning (KIN-535, KB KIN-A-14): pure grouping of tasks into waves that can run in parallel without
// conflicting. No I/O.

// PortSlots is the modulus of the per-task port offset (task-worktree.sh: 8100 + n mod 800).
const PortSlots = 800

// WaveTask is a task as the planner sees it. Repos and Areas are the declared touches (Areas are hot-spot
// areas such as migrations/, wiring, i18n); a task with no Areas touches everything in its repos.
type WaveTask struct {
	// ID identifies the task to the caller (PlanWaves carries it through unchanged and never reads it): task numbers
	// are not unique (LOC-5 and KIN-5).
	ID       string
	Number   int
	Priority int // lower runs first
	Repos    []string
	Areas    []string
	// Migration must be derived by the caller from the task itself (its declared touches), never from untrusted
	// free text such as the issue description.
	Migration bool
}

// portSlot is n mod PortSlots, normalised to be non-negative (Go's % keeps the sign of n).
func portSlot(n int) int { return ((n % PortSlots) + PortSlots) % PortSlots }

// WavesConflict reports whether two tasks must not run at the same time.
func WavesConflict(a, b WaveTask) bool {
	if portSlot(a.Number) == portSlot(b.Number) {
		return true
	}
	if a.Migration && b.Migration {
		return true
	}
	return sharesRepo(a, b) && (len(a.Areas) == 0 || len(b.Areas) == 0 || sharesArea(a.Areas, b.Areas))
}

func sharesRepo(a, b WaveTask) bool {
	// Deliberate fail-safe: a task with no declared repo is treated as touching every repo.
	if len(a.Repos) == 0 || len(b.Repos) == 0 {
		return true
	}
	return intersects(a.Repos, b.Repos)
}

func sharesArea(a, b []string) bool { return intersects(a, b) }

func intersects(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// PlanWaves orders tasks (priority, then Number as FIFO) and packs them greedily into waves of at most max tasks
// (max <= 0 means 1) where no two tasks conflict. Contract: only waves[0] is runnable now. It is compatible with
// inFlight tasks and holds at most max-len(inFlight) tasks (empty if no slot is free or everything conflicts with
// in-flight work). Later waves assume in-flight work is finished and are NOT checked against it: the caller must
// run waves[0] only and re-plan after each completion. The input slices are not modified.
func PlanWaves(tasks, inFlight []WaveTask, max int) [][]WaveTask {
	if max <= 0 {
		max = 1
	}
	rest := append([]WaveTask(nil), tasks...)
	sort.SliceStable(rest, func(i, j int) bool {
		if rest[i].Priority != rest[j].Priority {
			return rest[i].Priority < rest[j].Priority
		}
		return rest[i].Number < rest[j].Number
	})
	var waves [][]WaveTask
	for len(rest) > 0 {
		wave := []WaveTask{}
		limit := max
		if len(waves) == 0 {
			limit = max - len(inFlight)
		}
		var left []WaveTask
		for _, t := range rest {
			ok := len(wave) < limit
			if ok && len(waves) == 0 {
				for _, f := range inFlight {
					if WavesConflict(t, f) {
						ok = false
						break
					}
				}
			}
			for _, w := range wave {
				if ok && WavesConflict(t, w) {
					ok = false
				}
			}
			if ok {
				wave = append(wave, t)
			} else {
				left = append(left, t)
			}
		}
		if len(wave) == 0 && len(waves) > 0 {
			// cannot happen (a task never conflicts with an empty wave), guard against looping
			wave, left = left[:1], left[1:]
		}
		waves = append(waves, wave)
		rest = left
	}
	return waves
}
