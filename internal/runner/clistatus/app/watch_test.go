package app

import (
	"context"
	"testing"
	"time"
)

// KIN-285: the watcher reports only differences, with what was there before, and stops with its context.
func TestWatcherReportsChanges(t *testing.T) {
	t.Parallel()
	type change struct {
		name     string
		was, now Binary
	}
	bins := make(chan map[string]Binary, 1)
	got := make(chan change, 4)
	ticks := make(chan time.Time)
	w := &Watcher{Binaries: func() map[string]Binary { return <-bins },
		Changed: func(name string, was, now Binary) { got <- change{name, was, now} },
		tick:    func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }}
	v1, v2 := Binary{Path: "/bin/claude", ID: "1"}, Binary{Path: "/bin/claude", ID: "2"}
	bins <- map[string]Binary{"claude": v1, "codex": {}}
	w.Look()
	if c := <-got; c != (change{"claude", Binary{}, v1}) || len(got) != 0 {
		t.Fatalf("first look %+v, %d more", c, len(got))
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	for _, next := range []map[string]Binary{{"claude": v1, "codex": {}}, {"claude": v2, "codex": {}}, {"claude": {}, "codex": {}}} {
		bins <- next
		ticks <- t0
	}
	if c := <-got; c != (change{"claude", v1, v2}) {
		t.Fatalf("update %+v", c)
	}
	if c := <-got; c != (change{"claude", v2, Binary{}}) {
		t.Fatalf("removal %+v", c)
	}
	cancel()
	<-done
}
