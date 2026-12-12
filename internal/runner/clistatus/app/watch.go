package app

import (
	"context"
	"maps"
	"slices"
	"time"
)

// Binary is an AI CLI's file on this machine; the zero value: none was found.
type Binary struct {
	Path string // where tasks run it from; "" when the runner cannot use it
	ID   string // changes with the file's content
	// Outside is where it was seen when it is not on the runner's PATH: named in the runner's log, never run.
	Outside string
}

// Watcher notices AI CLIs installed, updated or removed while the runner runs (KIN-285), whether or not a Control
// Plane is connected. A look only stats a few files; no CLI is started and running attempts are not touched.
type Watcher struct {
	// Binaries are the CLIs' files now, by name.
	Binaries func() map[string]Binary
	// Changed is told each CLI whose file differs from the last look (the first look: each CLI found).
	Changed func(name string, was, now Binary)
	Poll    time.Duration // default DefaultPoll

	tick func(d time.Duration) (c <-chan time.Time, stop func()) // tests drive it by hand
	last map[string]Binary
}

// Look compares the CLIs with the last look. It is not safe for concurrent use (nor with Run).
func (w *Watcher) Look() {
	now := w.Binaries()
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if was := w.last[name]; was != now[name] {
			w.Changed(name, was, now[name])
		}
	}
	w.last = now
}

// Run looks every Poll until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	ch, stop := startTicker(w.tick, w.Poll)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ch:
			w.Look()
		}
	}
}
