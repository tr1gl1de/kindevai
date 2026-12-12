package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiterBurstAndRefill(t *testing.T) {
	t.Parallel()
	now := time.Unix(0, 0)
	l := New(Config{Burst: 3, Every: time.Minute, MaxKeys: 100}, func() time.Time { return now })
	for i := range 3 {
		if !l.Allow("a") {
			t.Fatalf("request %d denied within burst", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("4th request allowed")
	}
	if !l.Allow("b") {
		t.Fatal("other key affected")
	}
	now = now.Add(time.Minute)
	if !l.Allow("a") {
		t.Fatal("token not refilled after interval")
	}
	if l.Allow("a") {
		t.Fatal("refilled more than one token")
	}
}

func TestLimiterBoundsMemory(t *testing.T) {
	t.Parallel()
	now := time.Unix(0, 0)
	l := New(Config{Burst: 1, Every: time.Hour, MaxKeys: 10}, func() time.Time { return now })
	for i := range 1000 {
		l.Allow(fmt.Sprint(i))
	}
	if n := l.Len(); n > 10 {
		t.Fatalf("tracked keys = %d, want <= 10", n)
	}
}

func TestPeekDoesNotConsume(t *testing.T) {
	t.Parallel()
	now := time.Unix(0, 0)
	l := New(Config{Burst: 1, Every: time.Hour, MaxKeys: 10}, func() time.Time { return now })
	for range 3 {
		if !l.Peek("a") {
			t.Fatal("Peek consumed a token")
		}
	}
	if l.Len() != 0 {
		t.Fatal("Peek on an unknown key must not track it")
	}
	l.Allow("a")
	if l.Peek("a") {
		t.Fatal("Peek true with an empty bucket")
	}
}

// KIN-153 regression: one IPv6 client holds a whole /64 and could rotate addresses inside it for a fresh budget on
// every attempt, so IPv6 address keys share one bucket per /64. IPv4 and IPv4-mapped addresses and non-address
// keys (accounts, users) stay as they are.
func TestIPv6AddressesShareABucketPerSlash64(t *testing.T) {
	t.Parallel()
	l := New(Config{Burst: 1, Every: time.Hour, MaxKeys: 100}, time.Now)
	for _, c := range []struct {
		first, second string
		shared        bool
	}{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", true},
		{"2001:db8:1:3::1", "2001:db8:1:4::1", false},
		{"192.0.2.1", "192.0.2.2", false},
		{"::ffff:192.0.2.3", "::ffff:192.0.2.4", false},
		{"alice", "alice", true},
	} {
		if !l.Allow(c.first) {
			t.Fatalf("%s: first request denied", c.first)
		}
		if got := l.Peek(c.second) && l.Allow(c.second); got == c.shared {
			t.Errorf("%s then %s: second allowed = %v, want shared bucket %v", c.first, c.second, got, c.shared)
		}
	}
}
