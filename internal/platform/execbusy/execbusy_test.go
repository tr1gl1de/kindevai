package execbusy

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"
)

func TestRetriesBusyThenSucceeds(t *testing.T) {
	t.Parallel()
	calls, slept := 0, 0
	got, err := Retry(context.Background(), func(time.Duration) { slept++ }, func() (string, error) {
		calls++
		if calls == 1 {
			return "", fmt.Errorf("fork/exec x: %w", syscall.ETXTBSY)
		}
		return "ok", nil
	})
	if err != nil || got != "ok" || calls != 2 || slept != 1 {
		t.Fatalf("got %q err %v calls %d slept %d", got, err, calls, slept)
	}
}

func TestBoundedRetriesGiveTheBusyError(t *testing.T) {
	t.Parallel()
	calls := 0
	_, err := Retry(context.Background(), func(time.Duration) {}, func() (int, error) {
		calls++
		return 0, syscall.ETXTBSY
	})
	if !errors.Is(err, syscall.ETXTBSY) || calls != Attempts {
		t.Fatalf("err %v calls %d", err, calls)
	}
}

func TestOtherErrorsAreNotRetried(t *testing.T) {
	t.Parallel()
	calls := 0
	boom := errors.New("boom")
	_, err := Retry(context.Background(), func(time.Duration) {}, func() (int, error) { calls++; return 0, boom })
	if !errors.Is(err, boom) || calls != 1 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}

func TestStopsWhenContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	_, err := Retry(ctx, func(time.Duration) { cancel() }, func() (int, error) { calls++; return 0, syscall.ETXTBSY })
	if err == nil || calls != 1 {
		t.Fatalf("err %v calls %d", err, calls)
	}
}
