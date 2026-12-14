package domain

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// Repository mirrors on a runner (KIN-168, KB KIN-A-26/KIN-A-16): the repos space consumer broken down per mirror,
// and the Owner's prune of the mirrors no project of the runner uses any more. Names only: no runner path ever
// reaches the Control Plane.

// MaxMirrors bounds the mirrors of one measurement or prune result.
const MaxMirrors = 256

// Mirror is the disk usage of one repository mirror ("owner/name"); Partial: a lower bound.
type Mirror struct {
	Repository string
	Bytes      int64
	Partial    bool
}

// ValidRepository reports whether r is an "owner/name" repository name.
func ValidRepository(r string) bool { return seededRepoRe.MatchString(r) }

func checkMirrors(ms []Mirror) error {
	if len(ms) > MaxMirrors {
		return &ValidationError{Field: "mirrors", Code: "too_many"}
	}
	seen := map[string]bool{}
	for _, m := range ms {
		if !ValidRepository(m.Repository) {
			return &ValidationError{Field: "mirrors", Code: "repository_format"}
		}
		if m.Bytes < 0 {
			return &ValidationError{Field: "mirrors", Code: "negative"}
		}
		k := strings.ToLower(m.Repository)
		if seen[k] {
			return &ValidationError{Field: "mirrors", Code: "duplicate_repository"}
		}
		seen[k] = true
	}
	return nil
}

// WithMirrors returns c with its per-mirror breakdown, largest first.
func (c SpaceConsumers) WithMirrors(ms []Mirror) (SpaceConsumers, error) {
	if err := checkMirrors(ms); err != nil {
		return SpaceConsumers{}, err
	}
	out := slices.Clone(ms)
	if out == nil {
		out = []Mirror{}
	}
	slices.SortFunc(out, func(a, b Mirror) int {
		if x := cmp.Compare(b.Bytes, a.Bytes); x != 0 {
			return x
		}
		return strings.Compare(a.Repository, b.Repository)
	})
	c.Mirrors = out
	return c, nil
}

// PruneStatus is the state of a mirror prune.
type PruneStatus string

const (
	PrunePending  PruneStatus = "pending"   // sent to the runner, no result yet
	PruneDone     PruneStatus = "done"      // the runner deleted what it could (possibly nothing)
	PruneFailed   PruneStatus = "failed"    // see Code
	PruneTimedOut PruneStatus = "timed_out" // derived: pending for longer than PruneTimeout
)

// PruneTimeout is how long a prune may stay pending before it is shown as timed out (the Owner may then repeat it).
const PruneTimeout = 10 * time.Minute

// PruneCodeFailed: the prune failed (also set by the Control Plane for a result it cannot accept).
const PruneCodeFailed = "failed"

// Failure codes a runner reports.
var pruneCodes = []string{"", "busy", PruneCodeFailed}

// ErrPruneCompleted: the prune already has its result.
var ErrPruneCompleted = errors.New("mirror prune already completed")

// ErrPruneRunning: a prune of the runner is still pending.
var ErrPruneRunning = errors.New("a mirror prune is already running on this runner")

// ErrRunnerOffline: the action needs the runner online.
var ErrRunnerOffline = errors.New("the runner is not online")

// MirrorPrune is one Owner request to prune a runner's unused mirrors.
type MirrorPrune struct {
	ID          string
	RunnerID    string
	RequestedBy string
	RequestedAt time.Time
	Status      PruneStatus // stored: pending, done or failed
	Code        string
	Removed     []Mirror
	Skipped     int
	FreedBytes  int64
	CompletedAt *time.Time
}

// NewMirrorPrune starts a prune.
func NewMirrorPrune(id, runnerID, by string, now time.Time) MirrorPrune {
	return MirrorPrune{ID: id, RunnerID: runnerID, RequestedBy: by, RequestedAt: now, Status: PrunePending, Removed: []Mirror{}}
}

// StatusAt derives timed_out from a pending prune's age.
func (p MirrorPrune) StatusAt(now time.Time) PruneStatus {
	if p.Status == PrunePending && !now.Before(p.RequestedAt.Add(PruneTimeout)) {
		return PruneTimedOut
	}
	return p.Status
}

// Complete records the runner's result (untrusted input: validated). A result arriving after the timeout still
// counts: the runner did delete those mirrors.
func (p *MirrorPrune) Complete(code string, removed []Mirror, skipped int, freed int64, now time.Time) error {
	if p.Status != PrunePending {
		return ErrPruneCompleted
	}
	if !slices.Contains(pruneCodes, code) {
		return &ValidationError{Field: "code", Code: "unknown"}
	}
	if skipped < 0 || freed < 0 {
		return &ValidationError{Field: "result", Code: "negative"}
	}
	if err := checkMirrors(removed); err != nil {
		return err
	}
	p.Status, p.Code, p.Skipped, p.FreedBytes, p.CompletedAt = PruneDone, code, skipped, freed, &now
	if code != "" {
		p.Status = PruneFailed
	}
	p.Removed = slices.Clone(removed)
	if p.Removed == nil {
		p.Removed = []Mirror{}
	}
	return nil
}
