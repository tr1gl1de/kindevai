package domain

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"time"
)

// CLI usage limits (KIN-142, KB KIN-A-29 §4): the latest snapshot of each AI CLI's subscription limit windows a
// runner reported (KIN-141), kept per runner and CLI. A snapshot is telemetry: numbers, times and short validated
// labels only — never a token, an email or a header.

// Thresholds of a snapshot.
const (
	// UsageStaleAfter: a snapshot observed longer ago is stale — shown with a marker, never used to hold a CLI or
	// raise an alert.
	UsageStaleAfter = 30 * time.Minute
	// UsageHighPercent: a window this full ranks the runner below the others for that CLI.
	UsageHighPercent = 90.0
	// UsageFullPercent: a window this full (or a rejected status) holds the CLI until the window resets.
	UsageFullPercent = 100.0
	// UsageRefreshEvery is the least time between two refresh requests for one runner's CLI (the runner applies the
	// same bound, protocol.UsageRefreshMinSeconds).
	UsageRefreshEvery = 5 * time.Minute
)

// Bounds of a snapshot.
const (
	MaxUsageWindows   = 8
	MaxUsageSnapshots = 4
	maxUsageAge       = 30 * 24 * time.Hour
	maxWindowMinutes  = 366 * 24 * 60
	// MaxUsageResetAhead bounds a believable reset time (the longest vendor window is a week).
	MaxUsageResetAhead = 31 * 24 * time.Hour
	// usageResetJitter: a mark whose window reports a reset this close to the open mark's keeps the open mark, so a
	// reset time that jitters between snapshots does not resolve and raise the alert again.
	usageResetJitter = 5 * time.Minute
)

// Usage statuses (the CLI vendor's words) and sources (how the runner observed it).
const (
	UsageAllowed        = "allowed"
	UsageAllowedWarning = "allowed_warning"
	UsageRejected       = "rejected"
)

var (
	usageStatuses = []string{UsageAllowed, UsageAllowedWarning, UsageRejected}
	usageSources  = []string{"stream", "rollout", "probe"}
	usageCLIs     = []string{"claude", "codex"}
	windowKindRe  = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	accountRe     = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,32}$`)
)

// KnownUsageCLI reports an AI CLI whose usage the Control Plane keeps.
func KnownUsageCLI(cli string) bool { return slices.Contains(usageCLIs, cli) }

// UsageWindow is one limit window of a CLI: how full it is and when it resets (nil: unknown).
type UsageWindow struct {
	Kind          string // five_hour, seven_day, seven_day_opus, primary, …
	UsedPercent   float64
	ResetsAt      *time.Time
	WindowMinutes int
}

// Reset reports a window whose reset time has passed at now: its usage is unknown until the next snapshot.
func (w UsageWindow) Reset(now time.Time) bool { return w.ResetsAt != nil && !now.Before(*w.ResetsAt) }

// UsageSnapshot is a CLI's limit windows on a runner as last observed. ObservedAt is on the Control Plane's clock
// (received minus the runner's reported age), so a runner's clock never decides what is newer.
type UsageSnapshot struct {
	RunnerID   string
	CLI        string
	Account    string // a plan label when the CLI exposes one
	Windows    []UsageWindow
	Status     string
	Source     string
	ObservedAt time.Time
	ReceivedAt time.Time
}

// NewUsageSnapshot validates a snapshot a runner reported at receivedAt, observed ageSeconds before.
func NewUsageSnapshot(runnerID, cli, account string, windows []UsageWindow, status, source string, ageSeconds int64,
	receivedAt time.Time) (UsageSnapshot, error) {
	bad := func(field, code string) (UsageSnapshot, error) {
		return UsageSnapshot{}, &ValidationError{Field: "usage." + field, Code: code}
	}
	switch {
	case !KnownUsageCLI(cli):
		return bad("cli", "unknown")
	case !accountRe.MatchString(account):
		return bad("account", "format")
	case !slices.Contains(usageStatuses, status):
		return bad("status", "unknown")
	case !slices.Contains(usageSources, source):
		return bad("source", "unknown")
	case len(windows) > MaxUsageWindows:
		return bad("windows", "too_many")
	case ageSeconds < 0:
		ageSeconds = 0
	}
	age := min(time.Duration(ageSeconds)*time.Second, maxUsageAge)
	ws := make([]UsageWindow, 0, len(windows))
	for _, w := range windows {
		switch {
		case !windowKindRe.MatchString(w.Kind):
			return bad("windows.kind", "format")
		case math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) || w.UsedPercent < 0:
			return bad("windows.usedPercent", "out_of_range")
		case w.WindowMinutes < 0 || w.WindowMinutes > maxWindowMinutes:
			return bad("windows.windowMinutes", "out_of_range")
		case slices.ContainsFunc(ws, func(x UsageWindow) bool { return x.Kind == w.Kind }):
			return bad("windows.kind", "duplicate")
		}
		w.UsedPercent = min(w.UsedPercent, UsageFullPercent)
		if w.ResetsAt != nil {
			t := w.ResetsAt.UTC()
			w.ResetsAt = &t
			// A reset further ahead than the window can last (or MaxUsageResetAhead) is not believable: it is
			// treated as unknown, so a runner cannot hold its CLI for longer than a real window would.
			limit := MaxUsageResetAhead
			if w.WindowMinutes > 0 {
				limit = min(limit, time.Duration(w.WindowMinutes)*time.Minute+time.Hour)
			}
			if t.After(receivedAt.Add(limit)) {
				w.ResetsAt = nil
			}
		}
		ws = append(ws, w)
	}
	at := receivedAt.UTC()
	return UsageSnapshot{RunnerID: runnerID, CLI: cli, Account: account, Windows: ws, Status: status, Source: source,
		ObservedAt: at.Add(-age), ReceivedAt: at}, nil
}

// Stale reports a snapshot too old at now to act on.
func (s UsageSnapshot) Stale(now time.Time) bool { return now.Sub(s.ObservedAt) > UsageStaleAfter }

// High reports a fresh snapshot with a window at UsageHighPercent or more that has not reset yet (or a rejected
// status): routing ranks the runner below the others for this CLI.
func (s UsageSnapshot) High(now time.Time) bool {
	if s.Stale(now) {
		return false
	}
	return len(s.Full(now)) > 0 || slices.ContainsFunc(s.Windows, func(w UsageWindow) bool {
		return !w.Reset(now) && w.UsedPercent >= UsageHighPercent
	})
}

// Full returns the windows of a fresh snapshot that are used up with a known reset still ahead: every window at
// UsageFullPercent, or — when the status is rejected and none is — the fullest window with a known reset. A stale
// snapshot, or a full window without a reset time, never counts: unknown data never blocks a CLI.
func (s UsageSnapshot) Full(now time.Time) []UsageWindow {
	if s.Stale(now) {
		return nil
	}
	ahead := func(w UsageWindow) bool { return w.ResetsAt != nil && !w.Reset(now) }
	var out []UsageWindow
	for _, w := range s.Windows {
		if ahead(w) && w.UsedPercent >= UsageFullPercent {
			out = append(out, w)
		}
	}
	if len(out) > 0 || s.Status != UsageRejected {
		return out
	}
	var best *UsageWindow
	for i, w := range s.Windows {
		if ahead(w) && (best == nil || w.UsedPercent > best.UsedPercent) {
			best = &s.Windows[i]
		}
	}
	if best == nil {
		return nil
	}
	return []UsageWindow{*best}
}

// HoldUntil is when a used-up CLI is usable again (the latest reset of its full windows); false when it is not
// used up by a fresh snapshot.
func (s UsageSnapshot) HoldUntil(now time.Time) (time.Time, bool) {
	var until time.Time
	for _, w := range s.Full(now) {
		if w.ResetsAt.After(until) {
			until = *w.ResetsAt
		}
	}
	return until, !until.IsZero()
}

// Levels of a usage alert mark.
const (
	UsageMarkFull = "full" // the cli_usage_limit_hit alert
	UsageMarkHigh = "high" // the optional ≥ UsageHighPercent notice
)

// UsageMark is an alert raised for one window of a runner's CLI and not resolved yet: it is resolved once the
// window resets (its ResetsAt passes) or a fresh snapshot no longer shows it.
type UsageMark struct {
	Level    string    `json:"level"`
	Window   string    `json:"window"`
	ResetsAt time.Time `json:"resetsAt"`
}

// DedupKey groups the alert of a mark: runner + CLI + window + reset time (a new window period is a new alert).
func (m UsageMark) DedupKey(runnerID, cli string) string {
	prefix := "cli-usage"
	if m.Level == UsageMarkHigh {
		prefix = "cli-usage-high"
	}
	return fmt.Sprintf("%s/%s/%s/%s/%d", prefix, runnerID, cli, m.Window, m.ResetsAt.Unix())
}

// UsageMarks is the alert bookkeeping after a snapshot (or a sweep without one): the marks to keep, the alerts to
// raise and the alerts to resolve.
type UsageMarks struct {
	Keep, Raise, Resolve []UsageMark
}

// NextUsageMarks decides the alerts of a runner's CLI at now. prev are its unresolved marks; s is a newly stored
// snapshot (nil for a periodic sweep). A fresh snapshot replaces the marks with its used-up windows (and, with
// notifyHigh, its windows at UsageHighPercent or more with a known reset); a stale snapshot or a sweep only
// resolves marks whose window has reset.
func NextUsageMarks(prev []UsageMark, s *UsageSnapshot, now time.Time, notifyHigh bool) UsageMarks {
	var out UsageMarks
	if s == nil || s.Stale(now) {
		for _, m := range prev {
			if now.Before(m.ResetsAt) {
				out.Keep = append(out.Keep, m)
			} else {
				out.Resolve = append(out.Resolve, m)
			}
		}
		return out
	}
	full := s.Full(now)
	for _, w := range full {
		out.Keep = append(out.Keep, UsageMark{Level: UsageMarkFull, Window: w.Kind, ResetsAt: *w.ResetsAt})
	}
	if notifyHigh {
		for _, w := range s.Windows {
			if w.ResetsAt != nil && !w.Reset(now) && w.UsedPercent >= UsageHighPercent &&
				!slices.ContainsFunc(full, func(f UsageWindow) bool { return f.Kind == w.Kind }) {
				out.Keep = append(out.Keep, UsageMark{Level: UsageMarkHigh, Window: w.Kind, ResetsAt: *w.ResetsAt})
			}
		}
	}
	near := func(a UsageMark) func(UsageMark) bool {
		return func(b UsageMark) bool {
			d := a.ResetsAt.Sub(b.ResetsAt)
			return a.Level == b.Level && a.Window == b.Window && d <= usageResetJitter && d >= -usageResetJitter
		}
	}
	for i, m := range out.Keep {
		if j := slices.IndexFunc(prev, near(m)); j >= 0 {
			out.Keep[i] = prev[j]
		}
	}
	same := func(a UsageMark) func(UsageMark) bool {
		return func(b UsageMark) bool {
			return a.Level == b.Level && a.Window == b.Window && a.ResetsAt.Equal(b.ResetsAt)
		}
	}
	for _, m := range out.Keep {
		if !slices.ContainsFunc(prev, same(m)) {
			out.Raise = append(out.Raise, m)
		}
	}
	for _, m := range prev {
		if !slices.ContainsFunc(out.Keep, same(m)) {
			out.Resolve = append(out.Resolve, m)
		}
	}
	return out
}
