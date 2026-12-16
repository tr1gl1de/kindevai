package app

import (
	"encoding/json"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// SessionPurger removes a finished task's CLI sessions from the runner's own session store (KIN-239).
type SessionPurger interface {
	// Detach takes the task's sessions out of use at once and reports whether there were any; EmptyTrash then removes
	// what was detached, which may take a while.
	Detach(project, task string) (bool, error)
	EmptyTrash() error
}

// purgeCommand applies sessions.purge. It never fails the command: what could not be removed goes with the store's
// own expiry.
func (x *Executor) purgeCommand(cmd protocol.Command) {
	var p protocol.SessionsPurge
	err := json.Unmarshal(cmd.Body, &p)
	if err == nil {
		err = p.Validate()
	}
	if err != nil {
		x.logger().Warn("malformed session purge ignored", "id", cmd.ID, "err", err)
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.Sessions == nil || x.closed.Load() {
		return
	}
	active := x.activeOf(p)
	if len(active) == 0 {
		x.purge(p)
		return
	}
	// The task is finished on the Control Plane, but its last attempt still stops here: its CLI writes the store.
	x.wg.Go(func() {
		for _, r := range active {
			select {
			case <-r.done:
			case <-x.lifetime().Done():
				return
			}
		}
		x.mu.Lock()
		defer x.mu.Unlock()
		if len(x.activeOf(p)) > 0 {
			x.logger().Info("the task was retried meanwhile; its CLI sessions stay", "task", p.Task)
			return
		}
		x.purge(p)
	})
}

// activeOf lists the attempts of the task that have not ended. Called with x.mu held.
func (x *Executor) activeOf(p protocol.SessionsPurge) []*run {
	var out []*run
	for _, r := range x.runs {
		r.recMu.Lock()
		same := r.rec.Project == p.Project && r.rec.Task == p.Task
		r.recMu.Unlock()
		if same && !ended(r) {
			out = append(out, r)
		}
	}
	return out
}

// purge detaches the task's sessions. Called with x.mu held, so that no attempt of the task starts meanwhile; the
// removal itself runs without it.
func (x *Executor) purge(p protocol.SessionsPurge) {
	if x.Resumable != nil { // KIN-418: the task's sessions are no longer there to resume
		x.Resumable.ForgetTask(p.Project, p.Task)
	}
	found, err := x.Sessions.Detach(p.Project, p.Task)
	if err != nil {
		x.logger().Warn("the finished task's CLI sessions were not removed", "task", p.Task, "err", err)
		return
	}
	if !found {
		return
	}
	x.wg.Go(func() {
		if err := x.Sessions.EmptyTrash(); err != nil {
			x.logger().Warn("removing the finished task's CLI sessions", "task", p.Task, "err", err)
			return
		}
		x.logger().Info("removed the finished task's CLI sessions", "task", p.Task)
	})
}
