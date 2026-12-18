package domain

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// Revision of a running task's plan (KIN-534). A message that turns into a step or an instruction makes a new plan
// revision while the task runs. It needs no approval of its own: it may only reshape the work that has not started
// and never widens what the approved plan allows. CheckRevision decides that, ApplyRevision carries it into the
// execution.

// scopeCovers reports whether a path scope entry lies inside one of the allowed entries (equal, below one, or the
// repository root).
func scopeCovers(allowed []string, p string) bool {
	p = path.Clean(p)
	return slices.ContainsFunc(allowed, func(a string) bool {
		a = path.Clean(a)
		return a == "." || p == a || strings.HasPrefix(p, a+"/")
	})
}

func stepSame(a, b PlanStep) bool {
	return a.Repository == b.Repository && a.StepRole() == b.StepRole() && slices.Equal(a.DependsOn, b.DependsOn) &&
		slices.Equal(a.Scope, b.Scope) && slices.Equal(a.Capabilities, b.Capabilities) && slices.Equal(a.Reads, b.Reads)
}

// CheckRevision decides whether next may replace cur in the running execution e. A step that has left PENDING keeps
// its definition and stays in the plan; a PENDING step may change or go. A step that is new or changed stays within
// what cur allows: its repository and reads, capabilities and paths, and the plan runs no more steps at once than
// cur did. The effective risk is compared by the caller (it needs the Policy Evaluator).
func CheckRevision(cur, next Plan, e Execution) error {
	cur, next = cur.Normalize(), next.Normalize()
	if e.State != ExecutionRunning {
		return fmt.Errorf("execution %s is %s: revise: %w", e.ID, e.State, ErrInvalidTransition)
	}
	nextByKey := map[string]PlanStep{}
	for _, s := range next.Steps {
		nextByKey[s.Key] = s
	}
	curByKey := map[string]PlanStep{}
	var repos, caps, reads, scopes = cur.TouchedRepositories(), []string{}, []string{}, map[string][]string{}
	for _, s := range cur.Steps {
		curByKey[s.Key] = s
		caps = append(caps, s.Capabilities...)
		reads = append(reads, s.Reads...)
		scopes[s.Repository] = append(scopes[s.Repository], s.Scope...)
	}
	for _, st := range e.Steps {
		if st.State == StepPending || st.State == StepCancelled {
			continue
		}
		ns, ok := nextByKey[st.Key]
		if !ok {
			return invalid("steps."+st.Key, "revision_drops_started_step")
		}
		if os, had := curByKey[st.Key]; had && !stepSame(os, ns) {
			return invalid("steps."+st.Key, "revision_changes_started_step")
		}
	}
	if next.MaxParallel > cur.MaxParallel {
		return invalid("maxParallel", "revision_widens_parallelism")
	}
	for _, s := range next.Steps {
		if os, had := curByKey[s.Key]; had && stepSame(os, s) {
			continue
		}
		f := "steps." + s.Key
		switch {
		case !slices.Contains(repos, s.Repository):
			return invalid(f+".repository", "revision_widens_repository")
		case slices.ContainsFunc(s.Capabilities, func(c string) bool { return !slices.Contains(caps, c) }):
			return invalid(f+".capabilities", "revision_widens_capabilities")
		case slices.ContainsFunc(s.Reads, func(r string) bool { return !slices.Contains(reads, r) }):
			return invalid(f+".reads", "revision_widens_reads")
		case slices.ContainsFunc(s.Scope, func(p string) bool { return !scopeCovers(scopes[s.Repository], p) }):
			return invalid(f+".scope", "revision_widens_scope")
		}
	}
	return nil
}

// ApplyRevision moves the execution to the plan revision rev (already checked by CheckRevision): PENDING steps the
// plan dropped are cancelled, the ones it keeps take its title and dependencies, its new steps are added PENDING,
// and what became ready is promoted. Steps that run or ran are untouched.
func (e *Execution) ApplyRevision(rev PlanRevision, newID func() string) error {
	if e.State != ExecutionRunning {
		return fmt.Errorf("execution %s is %s: revise: %w", e.ID, e.State, ErrInvalidTransition)
	}
	if rev.Number() <= e.PlanRevision {
		return ErrStaleRevision
	}
	p := rev.Plan()
	inPlan := map[string]bool{}
	for _, ps := range p.Steps {
		inPlan[ps.Key] = true
		if s := e.StepByKey(ps.Key); s != nil {
			if s.State == StepPending {
				s.Title, s.DependsOn = ps.Title, ps.DependsOn
			}
			continue
		}
		e.Steps = append(e.Steps, Step{ID: newID(), Key: ps.Key, Title: ps.Title, Repository: ps.Repository,
			DependsOn: ps.DependsOn, State: StepPending})
	}
	for i := range e.Steps {
		if s := &e.Steps[i]; !inPlan[s.Key] && s.State == StepPending {
			s.move(StepCancelled)
			s.Reason = fmt.Sprintf("dropped by plan revision %d", rev.Number())
		}
	}
	e.PlanRevision, e.PlanHash, e.MaxParallel = rev.Number(), rev.Hash(), p.MaxParallel
	e.promote()
	return nil
}

// ReviseRunning makes revision the current plan of a RUNNING task; the task keeps running and asks nobody.
func (t *Task) ReviseRunning(revision int, now time.Time) error {
	if t.State != TaskRunning {
		return fmt.Errorf("task %s: revise the plan in %s: %w", t.ID, t.State, ErrInvalidTransition)
	}
	if revision <= t.PlanRevision {
		return ErrStaleRevision
	}
	t.PlanRevision, t.UpdatedAt = revision, now
	return nil
}
