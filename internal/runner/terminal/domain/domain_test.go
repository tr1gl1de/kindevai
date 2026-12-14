package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewLimits(t *testing.T) {
	t.Parallel()
	l, err := NewLimits(0)
	if err != nil || l.MaxSessions != 1 || l.Idle != 15*time.Minute || l.Max != 60*time.Minute {
		t.Fatalf("default %+v %v", l, err)
	}
	if l, err := NewLimits(3); err != nil || l.MaxSessions != 3 {
		t.Fatalf("3 sessions: %+v %v", l, err)
	}
	for _, n := range []int{-1, 4, 100} {
		if _, err := NewLimits(n); !errors.Is(err, ErrSessions) {
			t.Errorf("%d sessions: %v", n, err)
		}
	}
}

func TestCheckExpiry(t *testing.T) {
	t.Parallel()
	l, _ := NewLimits(1)
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		name    string
		exp     int64
		wantErr error
	}{
		{"valid", now.Add(time.Hour).Unix(), nil},
		{"within skew after expiry", now.Add(-time.Minute).Unix(), nil},
		{"expired", now.Add(-l.Skew - time.Second).Unix(), ErrGrantExpired},
		{"too far ahead", now.Add(l.Max + l.Skew + time.Minute).Unix(), ErrGrantExpired},
	}
	for _, c := range cases {
		_, err := l.CheckExpiry(now, c.exp)
		if !errors.Is(err, c.wantErr) && (c.wantErr != nil || err != nil) {
			t.Errorf("%s: err %v, want %v", c.name, err, c.wantErr)
		}
	}
	// The session ends at the earlier of its own maximum and the grant's expiry (+ skew).
	if d, _ := l.CheckExpiry(now, now.Add(10*time.Minute).Unix()); !d.Equal(now.Add(10*time.Minute + l.Skew)) {
		t.Errorf("deadline %v", d)
	}
	if d, _ := l.CheckExpiry(now, now.Add(l.Max+time.Minute).Unix()); !d.Equal(now.Add(l.Max)) {
		t.Errorf("deadline %v", d)
	}
}

func TestEnd(t *testing.T) {
	t.Parallel()
	l, _ := NewLimits(1)
	t0 := time.Unix(1_800_000_000, 0)
	deadline := t0.Add(l.Max)
	if r, ok := l.End(t0.Add(time.Minute), t0, deadline); ok {
		t.Fatalf("ended early: %s", r)
	}
	if r, ok := l.End(t0.Add(l.Idle), t0, deadline); !ok || r != ReasonIdle {
		t.Fatalf("idle: %q %v", r, ok)
	}
	last := t0.Add(59 * time.Minute)
	if r, ok := l.End(t0.Add(l.Max), last, deadline); !ok || r != ReasonMax {
		t.Fatalf("max: %q %v", r, ok)
	}
}

func TestShellEnvKeepsOnlyTheAllowlist(t *testing.T) {
	t.Parallel()
	host := map[string]string{
		"HOME": "/home/op", "USER": "op", "LOGNAME": "op", "PATH": "/usr/bin:/bin", "LANG": "C.UTF-8", "LC_TIME": "C",
		"TZ": "UTC", "SHELL": "/bin/zsh", "TERM": "dumb",
		"KINDEV_RUNNER_PROJECTS": "p", "KINDEV_RUNNER_CLI_HOME": "/x", "HTTPS_PROXY": "http://u:pw@proxy",
		"ANTHROPIC_API_KEY": "sk-secret", "GITHUB_TOKEN": "ghp_x", "SSH_AUTH_SOCK": "/tmp/agent", "NOTIFY_SOCKET": "/run/s",
		"INVOCATION_ID": "x", "CREDENTIALS_DIRECTORY": "/run/credentials/kindevai-runner",
	}
	env := ShellEnv(func(k string) (string, bool) { v, ok := host[k]; return v, ok }, "/bin/bash")
	want := []string{"HOME=/home/op", "LANG=C.UTF-8", "LC_TIME=C", "LOGNAME=op", "PATH=/usr/bin:/bin",
		"SHELL=/bin/bash", "TERM=xterm-256color", "TZ=UTC", "USER=op"}
	slices.Sort(env)
	if !slices.Equal(env, want) {
		t.Fatalf("env\n%v\nwant\n%v", env, want)
	}
}

func TestShellEnvDefaultsPath(t *testing.T) {
	t.Parallel()
	env := ShellEnv(func(string) (string, bool) { return "", false }, "/bin/sh")
	if !slices.ContainsFunc(env, func(s string) bool { return strings.HasPrefix(s, "PATH=/") }) {
		t.Fatalf("no PATH: %v", env)
	}
}

func TestLoginArgv0(t *testing.T) {
	t.Parallel()
	if got := LoginArgv0("/usr/bin/zsh"); got != "-zsh" {
		t.Fatalf("%q", got)
	}
}

func TestValidSize(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		cols, rows int
		ok         bool
	}{{80, 24, true}, {1, 1, true}, {0, 24, false}, {80, 0, false}, {1001, 24, false}, {80, 5000, false}} {
		if ValidSize(c.cols, c.rows) != c.ok {
			t.Errorf("%dx%d", c.cols, c.rows)
		}
	}
}

// Review finding: idle time must not turn into unlimited credit for a later flood.
func TestBucketBoundsBursts(t *testing.T) {
	t.Parallel()
	t0 := time.Unix(1_800_000_000, 0)
	b := &Bucket{Rate: 1 << 20, Burst: 64 << 10}
	if d := b.Take(64<<10, t0); d != 0 {
		t.Fatalf("burst: %v", d)
	}
	if d := b.Take(1<<20, t0); d != time.Second {
		t.Fatalf("over the burst: %v", d)
	}
	later := t0.Add(time.Hour) // a quiet hour earns no more than one burst
	if d := b.Take(64<<10, later); d != 0 {
		t.Fatalf("after idle: %v", d)
	}
	if d := b.Take(1<<20, later); d != time.Second {
		t.Fatalf("idle credit: %v", d)
	}
	if d := (&Bucket{}).Take(1<<30, t0); d != 0 {
		t.Fatalf("no limit: %v", d)
	}
}
