// Package execbusy retries starting a freshly written executable while the kernel still refuses it with ETXTBSY.
//
// A process another goroutine forks while our write descriptor is open inherits that descriptor until its own exec,
// so executing the file meanwhile fails with "text file busy" (golang/go#22315). The descriptor is already closed
// here and the child drops it within milliseconds, so a short bounded retry at the exec site is enough — holding
// syscall.ForkLock across a long archive stream would starve every other fork instead.
package execbusy

import (
	"context"
	"errors"
	"syscall"
	"time"
)

// Attempts is the most tries; Delay the pause between them (about a second in all).
const (
	Attempts = 20
	Delay    = 50 * time.Millisecond
)

// Retry calls f until it stops failing with ETXTBSY, at most Attempts times, or ctx ends. sleep is time.Sleep in
// production (nil means that) and a stub in tests. The last error is returned as is.
func Retry[T any](ctx context.Context, sleep func(time.Duration), f func() (T, error)) (T, error) {
	if sleep == nil {
		sleep = time.Sleep
	}
	for i := 1; ; i++ {
		v, err := f()
		if !errors.Is(err, syscall.ETXTBSY) || i >= Attempts {
			return v, err
		}
		sleep(Delay)
		if ctx.Err() != nil {
			return v, err
		}
	}
}
