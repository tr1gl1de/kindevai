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

// closure is the keys step key transitively depends on in p.
func closure(p Plan, key string) map[string]bool {
	by := map[string]PlanStep{}
	for _, s := range p.Steps {
		by[s.Key] = s
	}
	out := map[string]bool{}
	var walk func(string)
	walk = func(k string) {
		for _, d := range by[k].DependsOn {
			if !out[d] {
				out[d] = true
				walk(d)
			}
		}
	}
	walk(key)
	return out
}

// subset reports whether every item of xs is in ys; extra names the first one that is not.
func subset(xs, ys []string) (string, bool) {
	for _, x := range xs {
		if !slices.Contains(ys, x) {
			return x, false
		}
	}
	return "", true
}

// allowance is what the current plan lets one repository's steps use.
type allowance struct{ caps, reads, scope []string }

// CheckRevision decides whether next may replace cur in the running execution e. A step that has left PENDING keeps
// its definition and stays in the plan; a PENDING step may change or go, but never loses an ordering gate: it keeps
// its dependencies (so a review before it still runs), its role, and a pending reviewer step is never dropped. A step
// that is new or changed stays within what cur allows for its own repository: reads, capabilities and paths; the plan
// lists of migrations, contracts and docs gain nothing; the plan runs no more steps at once than cur did; and a
// step a former revision cancelled does not come back. The effective risk is compared by the caller (it needs the
// Policy Evaluator).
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
	allow := map[string]*allowance{}
	for _, s := range cur.Steps {
		curByKey[s.Key] = s
		a := allow[s.Repository]
		if a == nil {
			a = &allowance{}
			allow[s.Repository] = a
		}
		a.caps, a.reads, a.scope = append(a.caps, s.Capabilities...), append(a.reads, s.Reads...), append(a.scope, s.Scope...)
	}
	for _, st := range e.Steps {
		if st.State == StepCancelled {
			if _, back := nextByKey[st.Key]; back {
				return invalid("steps."+st.Key, "revision_readds_cancelled_step")
			}
			continue
		}
		if st.State == StepPending {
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
	for _, os := range cur.Steps {
		ns, kept := nextByKey[os.Key]
		f := "steps." + os.Key
		if !kept {
			if os.StepRole() == StepRoleReviewer {
				return invalid(f, "revision_drops_reviewer")
			}
			continue
		}
		if ns.StepRole() != os.StepRole() {
			return invalid(f+".role", "revision_changes_role")
		}
		if _, ok := subset(os.DependsOn, ns.DependsOn); !ok {
			return invalid(f+".dependsOn", "revision_drops_dependency")
		}
		after := closure(next, os.Key)
		for d := range closure(cur, os.Key) {
			if curByKey[d].StepRole() == StepRoleReviewer && !after[d] {
				return invalid(f+".dependsOn", "revision_skips_review")
			}
		}
	}
	if next.MaxParallel > cur.MaxParallel {
		return invalid("maxParallel", "revision_widens_parallelism")
	}
	for _, l := range []struct {
		field    string
		cur, nxt []string
	}{{"migrations", cur.Migrations, next.Migrations}, {"contracts", cur.Contracts, next.Contracts}, {"docs", cur.Docs, next.Docs}} {
		if _, ok := subset(l.nxt, l.cur); !ok {
			return invalid(l.field, "revision_widens_impact")
		}
	}
	for _, s := range next.Steps {
		if os, had := curByKey[s.Key]; had && stepSame(os, s) {
			continue
		}
		f := "steps." + s.Key
		a := allow[s.Repository]
		if a == nil {
			return invalid(f+".repository", "revision_widens_repository")
		}
		if _, ok := subset(s.Capabilities, a.caps); !ok {
			return invalid(f+".capabilities", "revision_widens_capabilities")
		}
		if _, ok := subset(s.Reads, a.reads); !ok {
			return invalid(f+".reads", "revision_widens_reads")
		}
		if slices.ContainsFunc(s.Scope, func(p string) bool { return !scopeCovers(a.scope, p) }) {
			return invalid(f+".scope", "revision_widens_scope")
		}
	}
	return nil
}

// ApplyRevision moves the execution to the plan revision rev (already checked by CheckRevision): PENDING steps the
// plan dropped are cancelled, the ones it keeps take its repository, title and dependencies, its new steps are added
// PENDING, and what became ready is promoted. Steps that left PENDING are untouched.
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
			switch s.State {
			case StepPending:
				s.Title, s.Repository, s.DependsOn = ps.Title, ps.Repository, ps.DependsOn
			case StepCancelled:
				return invalid("steps."+ps.Key, "revision_readds_cancelled_step")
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
