package app

import (
	"context"
	"errors"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// A project is linked before its trigger tag exists, and YouTrack answers a search for an unknown tag with HTTP 400
// (KIN-348). That is a state to wait in, not a failure: the adapter stays healthy, YouTrack is asked less often, and the
// project's members read what is missing. The state is kept in memory: the first poll after a restart finds it again.

// ErrYouTrackTagMissing and ErrYouTrackProjectMissing: YouTrack refuses the search because the trigger tag, or the
// project, does not exist or the token's user cannot see it.
var (
	ErrYouTrackTagMissing     = errors.New("youtrack: no such tag, or the token's user cannot see it")
	ErrYouTrackProjectMissing = errors.New("youtrack: no such project, or the token's user cannot see it")
)

// WaitRecheck is how often a missing tag or project is looked for (or the poll interval, if longer).
const WaitRecheck = 5 * time.Minute

// What a binding waits for, as the project's view says it.
const (
	WaitingCheck   = "checking" // linked or changed a moment ago, not asked yet
	WaitingTag     = "tag_missing"
	WaitingProject = "project_missing"
)

// bindingCheck is the last answer about one binding.
type bindingCheck struct {
	target  string // the project and tag it is about: a changed binding is checked anew
	waiting string // WaitingTag, WaitingProject or "" when YouTrack took the search (or failed otherwise)
	at      time.Time
}

func bindingTarget(b domain.Binding) string { return b.ShortName + "\x00" + b.TriggerTag }

// check is the last answer about the binding as it is now; ok is false when YouTrack was not asked about it yet.
func (in *Intake) check(b domain.Binding) (c bindingCheck, ok bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if c, ok = in.checks[b.ProjectID]; !ok || c.target != bindingTarget(b) {
		return bindingCheck{}, false
	}
	return c, true
}

// due leaves out the bindings that wait for something in YouTrack and were asked about less than WaitRecheck ago.
func (in *Intake) due(all []domain.Binding) []domain.Binding {
	out := make([]domain.Binding, 0, len(all))
	for _, b := range all {
		if c, ok := in.check(b); !ok || c.waiting == "" || in.now().Sub(c.at) >= WaitRecheck {
			out = append(out, b)
		}
	}
	return out
}

// unchecked reports a binding YouTrack was never asked about, so a new link or tag does not wait for the next poll. It
// does so once per binding: while YouTrack is not connected or its circuit is open, the usual interval applies.
func (in *Intake) unchecked(ctx context.Context) bool {
	bindings, err := in.activeBindings(ctx)
	if err != nil {
		return false // the poll reports it
	}
	found := false
	for _, b := range bindings {
		if _, ok := in.check(b); ok {
			continue
		}
		in.mu.Lock()
		if in.hurried == nil {
			in.hurried = map[string]string{}
		}
		found = found || in.hurried[b.ProjectID] != bindingTarget(b)
		in.hurried[b.ProjectID] = bindingTarget(b)
		in.mu.Unlock()
	}
	return found
}

// settle records the outcome of a binding's poll and returns the error that is left: none when the binding only waits.
// The log says once that it waits and once that it is over.
func (in *Intake) settle(b domain.Binding, err error) error {
	prev, _ := in.check(b)
	now := bindingCheck{target: bindingTarget(b), at: in.now()}
	switch {
	case errors.Is(err, ErrYouTrackTagMissing):
		now.waiting, err = WaitingTag, nil
	case errors.Is(err, ErrYouTrackProjectMissing):
		now.waiting, err = WaitingProject, nil
	case err != nil: // an outage says nothing about the tag
		now.waiting = prev.waiting
	}
	if now.waiting != prev.waiting {
		msg := "youtrack intake waits for the tag or project: it does not exist or the token's user cannot see it"
		if now.waiting == "" {
			msg = "youtrack intake no longer waits"
		}
		in.logger().Info(msg, "project", b.ProjectID, "youtrackProject", b.ShortName, "tag", b.TriggerTag, "waiting", now.waiting)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.checks == nil {
		in.checks = map[string]bindingCheck{}
	}
	in.checks[b.ProjectID] = now
	return err
}

// describeWait says in the project's view what the binding waits for. A project on the built-in board waits for nothing.
func (in *Intake) describeWait(ctx context.Context, b domain.Binding, s *IntakeStatus) error {
	ok, err := in.Integrations.usesYouTrack(ctx, b.ProjectID)
	if err != nil || !ok {
		return err
	}
	c, known := in.check(b)
	switch {
	case !known:
		s.Waiting = WaitingCheck
	case c.waiting != "":
		s.Waiting, s.LastPolledAt = c.waiting, &c.at
	}
	return nil
}
