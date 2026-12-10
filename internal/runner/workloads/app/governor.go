package app

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// The Resource Governor's side of the manager (KIN-215). The governor suspends a runner by putting its reason in
// Runner.Hold (the reconcile loop drains and stops it, reported suspended with that reason) and resumes it by
// lifting that same hold. A hold of anyone else — manual (a stop action, manual off), a host shutdown — is never
// replaced nor lifted by the governor.

// governorReasons are the holds the governor sets.
var governorReasons = []string{protocol.ReasonCPUPressure, protocol.ReasonMemoryPressure, protocol.ReasonDiskPressure,
	protocol.ReasonIOPressure, protocol.ReasonNetworkPressure}

// ErrNotGoverned: the runner is not one the governor may suspend or resume now (unknown, off by hand, held by
// someone else, or its hold changed since the governor looked).
var ErrNotGoverned = errors.New("runner not under the governor's control")

// Governed is what the governor needs: the node's policy and CI budget from the last valid desired state, and the
// runners.
type Governed struct {
	Policy  protocol.ResourcePolicy
	Budget  *protocol.WorkloadBudget
	Runners []GovernedRunner
}

// GovernedRunner is one runner's spec and state.
type GovernedRunner struct {
	Spec      protocol.WorkloadRunner
	Actual    domain.State
	Hold      string
	ChangedAt int64 // unix ms
}

// Governed returns the node's runners (sorted by id); ok false before any desired state was applied.
func (m *Manager) Governed() (Governed, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Spec == nil {
		return Governed{}, false
	}
	g := Governed{Policy: m.st.Spec.Policy, Budget: m.st.Spec.Budget}
	for _, r := range m.st.Runners {
		g.Runners = append(g.Runners, GovernedRunner{Spec: r.Spec, Actual: r.Actual, Hold: r.Hold, ChangedAt: r.ChangedAt})
	}
	sort.Slice(g.Runners, func(i, j int) bool { return g.Runners[i].Spec.ID < g.Runners[j].Spec.ID })
	return g, true
}

// Suspend holds the runner for the governor's reason: the reconcile loop drains it (a running job finishes) and
// stops it. With force (a critical state the policy allows to kill in) the runner is killed at once, interrupting
// whatever operation holds it — also one the governor already holds (its job draining). The kill happens only if
// the governor's hold is still in place when the runner's lock is taken (a start or a manual stop in between wins).
func (m *Manager) Suspend(id, reason string, force bool) error {
	if !slices.Contains(governorReasons, reason) {
		return fmt.Errorf("%w: %q is not a governor reason", ErrNotGoverned, reason)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.st.Runners[id]
	switch {
	case !ok:
		return fmt.Errorf("%w: unknown runner %s", ErrNotGoverned, id)
	case !runnable(r):
		return fmt.Errorf("%w: %s is off by its desired state", ErrNotGoverned, id)
	case r.Hold != "" && (!force || !slices.Contains(governorReasons, r.Hold)):
		return fmt.Errorf("%w: %s is held (%s)", ErrNotGoverned, id, r.Hold)
	case m.closing:
		return errClosing
	}
	hold := r.Hold
	if hold == "" {
		prevHold, prevDrained := r.Hold, r.Drained
		r.Hold, r.Drained = reason, false
		if err := m.saveLocked(); err != nil {
			r.Hold, r.Drained = prevHold, prevDrained
			return err
		}
		hold = reason
		m.notify()
	}
	if !force {
		m.reconcileSoon()
		return nil
	}
	m.ops.Add(1) // under m.mu and before closing: never concurrent with Run's ops.Wait
	go func() {
		defer m.ops.Done()
		ctx, done, ok := m.acquire(id, true)
		if !ok {
			return
		}
		defer done()
		if !m.heldBy(id, hold) {
			return // started, stopped by hand or removed meanwhile: not the governor's to kill any more
		}
		if err := m.Engine.Kill(ctx, id); err != nil {
			m.log().Warn("workloads: governor force stop failed", "runner", id, "err", err)
			return // the hold stays: the next reconcile stops it
		}
		if err := m.Engine.Stop(ctx, id, 0); err != nil {
			m.log().Warn("workloads: governor force stop failed", "runner", id, "err", err)
			return
		}
		if m.heldBy(id, hold) {
			m.reach(id, domain.EvSuspended, hold, "force stopped by the resource governor")
		}
	}()
	return nil
}

// runnable: the spec wants the runner running (enabled, not off by hand, not removed by an action).
func runnable(r *Runner) bool {
	return r.Spec.Desired == protocol.DesiredEnabled && !r.Spec.ManualOff && !r.Removed
}

// heldBy reports whether the runner is still runnable and held for reason.
func (m *Manager) heldBy(id, reason string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.st.Runners[id]
	return ok && runnable(r) && r.Hold == reason
}

// Resume lifts the governor's hold reason from the runner (and only that hold), so the reconcile loop starts it.
func (m *Manager) Resume(id, reason string) error {
	if !slices.Contains(governorReasons, reason) {
		return fmt.Errorf("%w: %q is not a governor reason", ErrNotGoverned, reason)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.st.Runners[id]
	if !ok || r.Hold != reason || !runnable(r) {
		return fmt.Errorf("%w: %s is not held for %s or its spec keeps it off", ErrNotGoverned, id, reason)
	}
	r.Hold = ""
	if err := m.saveLocked(); err != nil {
		r.Hold = reason
		return err
	}
	m.notify()
	m.reconcileSoon()
	return nil
}

// Record queues a governor decision for the next runner.workloads.status (the Control Plane stores it once by id).
func (m *Manager) Record(d protocol.GovernorDecision) {
	d.Detail = detail(d.Detail)
	m.mu.Lock()
	m.decisions = append(m.decisions, d)
	if n := len(m.decisions) - 4*protocol.MaxStatusDecisions; n > 0 {
		m.decisions = slices.Delete(m.decisions, 0, n) // the oldest are dropped while the Control Plane is away
	}
	m.mu.Unlock()
	m.notify()
}
