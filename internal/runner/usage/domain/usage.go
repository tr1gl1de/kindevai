// Package domain is the runner's CLI usage context (KIN-141, KB KIN-A-29 §4): what an AI CLI's subscription limit
// windows looked like when the runner last saw them. A snapshot holds numbers, times and a few validated labels
// only — never a token, a cookie, an email or a raw header — and is advisory: it never widens a permission and never
// changes how an attempt runs or fails (the cli_limit classification of KIN-83 is the session context's). Pure Go.
package domain

import (
	"math"
	"regexp"
	"slices"
	"time"
)

// CLIs whose usage is tracked.
const (
	CLIClaude = "claude"
	CLICodex  = "codex"
)

// Sources of a snapshot.
const (
	SourceStream  = "stream"  // parsed passively from an attempt's CLI output
	SourceRollout = "rollout" // read from the CLI's local session files (Codex rollout), no tokens spent
	SourceProbe   = "probe"   // a zero-token usage query (`claude -p /usage`, --usage-probe)
)

// Statuses of a snapshot.
const (
	StatusAllowed  = "allowed"
	StatusWarning  = "allowed_warning"
	StatusRejected = "rejected"
)

// Bounds of a snapshot.
const (
	MaxWindows = 8
)

var (
	kindRe    = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	accountRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Window is one limit window: its kind (five_hour, seven_day, seven_day_opus, …), how much of it is used and when it
// resets (zero: unknown); Minutes is its length when the CLI says so (0: unknown).
type Window struct {
	Kind        string
	UsedPercent float64
	ResetsAt    time.Time
	Minutes     int
}

// Snapshot is one CLI's limit windows as observed at ObservedAt (the runner's clock).
type Snapshot struct {
	CLI string
	// Account is a short plan label when the CLI exposes one (Codex plan_type: plus, pro, …); never an email.
	Account    string
	Windows    []Window
	Status     string
	ObservedAt time.Time
	Source     string
}

// Clean validates and normalises a snapshot: unknown CLIs and sources, a missing time or no usable window refuse
// it; windows with a malformed kind or a non-finite value are dropped (the first of a kind wins, at most
// MaxWindows), percentages are clamped to 0..100, an account label that is not a short plain word is dropped and
// the status is one of the known ones (rejected whenever a window is full).
func (s Snapshot) Clean() (Snapshot, bool) {
	if (s.CLI != CLIClaude && s.CLI != CLICodex) || s.ObservedAt.IsZero() ||
		(s.Source != SourceStream && s.Source != SourceRollout && s.Source != SourceProbe) {
		return Snapshot{}, false
	}
	out := Snapshot{CLI: s.CLI, Source: s.Source, ObservedAt: s.ObservedAt.UTC()}
	if accountRe.MatchString(s.Account) {
		out.Account = s.Account
	}
	full := false
	for _, w := range s.Windows {
		if len(out.Windows) == MaxWindows {
			break
		}
		if !kindRe.MatchString(w.Kind) || math.IsNaN(w.UsedPercent) || math.IsInf(w.UsedPercent, 0) ||
			slices.ContainsFunc(out.Windows, func(o Window) bool { return o.Kind == w.Kind }) {
			continue
		}
		w.UsedPercent = min(max(w.UsedPercent, 0), 100)
		w.Minutes = max(w.Minutes, 0)
		if !w.ResetsAt.IsZero() {
			w.ResetsAt = w.ResetsAt.UTC()
		}
		full = full || w.UsedPercent >= 100
		out.Windows = append(out.Windows, w)
	}
	if len(out.Windows) == 0 {
		return Snapshot{}, false
	}
	switch {
	case full || s.Status == StatusRejected:
		out.Status = StatusRejected
	case s.Status == StatusWarning:
		out.Status = StatusWarning
	default:
		out.Status = StatusAllowed
	}
	return out, true
}

// Merge folds a newer observation of the same CLI into what is known: its windows replace those of the same kind,
// the others stay until they reset (as of now). An observation older than old is ignored.
func Merge(old, next Snapshot, now time.Time) Snapshot {
	if old.CLI == "" {
		return next
	}
	if next.ObservedAt.Before(old.ObservedAt) {
		return old
	}
	out := next
	out.Windows = slices.Clone(next.Windows)
	if out.Account == "" {
		out.Account = old.Account
	}
	for _, w := range old.Windows {
		if len(out.Windows) == MaxWindows {
			break
		}
		if (!w.ResetsAt.IsZero() && !w.ResetsAt.After(now)) ||
			slices.ContainsFunc(out.Windows, func(o Window) bool { return o.Kind == w.Kind }) {
			continue
		}
		out.Windows = append(out.Windows, w)
		if w.UsedPercent >= 100 { // a kept window is still full: the CLI is still limited
			out.Status = StatusRejected
		}
	}
	return out
}
