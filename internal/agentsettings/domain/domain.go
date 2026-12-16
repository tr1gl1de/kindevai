// Package domain is the agent settings context (KIN-425, epic KIN-416): what the runners report of the agent settings
// an attempt ran with — the repository's own settings file (untrusted, narrow only), the runner machine's settings
// (the operator's, trusted) — and the Owner's approvals of a repository file's widening lines.
//
// Effective rules = platform floor ∩ machine ∩ repository narrowing (KIN-424). A repository allow line the machine does
// not grant is dropped; the Owner can approve chosen dropped lines for the exact content (SHA-256) of the repository's
// .claude/settings.json. The approval travels with the assignment and the runner applies it only to the file it read
// itself with that very hash: a changed file is a new hash, and the approval no longer applies anywhere.
package domain

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ClaudeSettings is the only repository file whose lines can be approved (Codex widening — a wider sandbox, network on —
// cannot).
const ClaudeSettings = ".claude/settings.json"

// Bounds of what is kept of a report and of an approval.
const (
	MaxLines         = 32  // per list of a layer, and dropped / approved
	MaxLineLen       = 256 // a longer line is not kept (the runner reports it in More)
	MaxFiles         = 4   // repository settings files of one report
	MaxApprovedLines = 32
	MaxObservations  = 512 // per project, newest first, for the view
)

// Errors.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	// ErrStaleHash: no runner reported the repository's settings file with this content (it changed since, or never
	// was), so nothing of it can be approved.
	ErrStaleHash = errors.New("the settings file has changed")
	// ErrNotDropped: a line to approve is not one the runners reported as dropped from this file.
	ErrNotDropped = errors.New("not a dropped line of this file")
)

// ValidationError names an invalid field.
type ValidationError struct{ Field, Code string }

func (e *ValidationError) Error() string { return "invalid " + e.Field + ": " + e.Code }

var (
	hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// ruleRe is a Claude Code permission rule as the runner passes it on (session domain ValidClaudeRule).
	ruleRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,127}(\([^\x00-\x1f\x7f]*\))?$`)
	repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	codex  = []string{"read-only", "workspace-write", "danger-full-access"}
	modes  = []string{"safe", "read-only", "bypass"}
)

// ValidLine reports whether l is a permission line that can be approved: a rule, not masked.
func ValidLine(l string) bool {
	return len(l) <= MaxLineLen && utf8.ValidString(l) && ruleRe.MatchString(l) && !Masked(l)
}

// Redacted is the mark the redaction leaves where it masked a secret (platform redact.Placeholder).
const Redacted = "[redacted]"

// Masked reports a line in which a secret was masked (by the runner or the Control Plane): shown as it is, never
// approved, since it no longer names the line of the file.
func Masked(l string) bool { return strings.Contains(l, Redacted) }

// keptLine reports whether a reported line is kept: a valid rule, or a masked one (printable, bounded).
func keptLine(l string) bool {
	if ValidLine(l) {
		return true
	}
	return Masked(l) && len(l) <= MaxLineLen && utf8.ValidString(l) &&
		!strings.ContainsFunc(l, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// ValidHash reports whether h is a lower-case hex SHA-256.
func ValidHash(h string) bool { return hashRe.MatchString(h) }

// ValidRepository reports whether r is an "owner/name".
func ValidRepository(r string) bool { return repoRe.MatchString(r) }

// Layer is one layer of agent settings: Claude's permission lines, Codex's sandbox mode and network access.
type Layer struct {
	Allow        []string
	Deny         []string
	Ask          []string
	CodexSandbox string
	CodexNetwork *bool
}

func (l Layer) clean(more *int) Layer {
	out := Layer{Allow: lines(l.Allow, more), Deny: lines(l.Deny, more), Ask: lines(l.Ask, more)}
	if slices.Contains(codex, l.CodexSandbox) {
		out.CodexSandbox = l.CodexSandbox
	}
	if l.CodexNetwork != nil {
		v := *l.CodexNetwork
		out.CodexNetwork = &v
	}
	return out
}

// lines keeps the valid lines, at most MaxLines, without repeats; more counts what was left out.
func lines(in []string, more *int) []string {
	var out []string
	for _, l := range in {
		switch {
		case slices.Contains(out, l):
		case !keptLine(l) || len(out) == MaxLines:
			*more++
		default:
			out = append(out, l)
		}
	}
	return out
}

// File is a repository settings file by path and SHA-256.
type File struct {
	Path   string
	SHA256 string
}

// Observation is what one runner reported last of the agent settings of an attempt in a repository of a project:
// the repository layer (untrusted data, shown as text), the machine layer, the repository's allow lines it dropped and
// those an approval kept. Runner-reported, so it is cleaned (Clean) before it is kept.
type Observation struct {
	ProjectID  string
	Repository string
	RunnerID   string
	Files      []File
	Repo       Layer
	Machine    Layer
	Dropped    []string
	Approved   []string
	More       int
	// Mode is the CLI's permission mode on that run: approvals apply only in safe mode (else the runner reported the
	// approved lines as dropped).
	Mode   string
	SeenAt time.Time
}

// Clean bounds and checks a reported observation: invalid lines and files are left out (counted in More), a Codex
// sandbox the context does not know is dropped. ok is false when it cannot be kept at all.
func (o Observation) Clean() (Observation, bool) {
	if o.ProjectID == "" || o.RunnerID == "" || !ValidRepository(o.Repository) {
		return Observation{}, false
	}
	out := Observation{ProjectID: o.ProjectID, Repository: o.Repository, RunnerID: o.RunnerID, SeenAt: o.SeenAt.UTC(),
		More: max(o.More, 0)}
	if slices.Contains(modes, o.Mode) {
		out.Mode = o.Mode
	}
	for _, f := range o.Files {
		if len(out.Files) == MaxFiles || !ValidHash(f.SHA256) || (f.Path != ClaudeSettings && f.Path != ".codex/config.toml") {
			continue
		}
		out.Files = append(out.Files, f)
	}
	out.Repo, out.Machine = o.Repo.clean(&out.More), o.Machine.clean(&out.More)
	out.Dropped, out.Approved = lines(o.Dropped, &out.More), lines(o.Approved, &out.More)
	return out, true
}

// Hash is the SHA-256 of the file at path as observed ("" when it was not read).
func (o Observation) Hash(path string) string {
	for _, f := range o.Files {
		if f.Path == path {
			return f.SHA256
		}
	}
	return ""
}

// Approval is the Owner's approval of widening lines of a repository settings file, bound to its content.
type Approval struct {
	ProjectID  string
	Repository string
	Path       string
	SHA256     string
	Allow      []string
	ByID       string
	By         string
	At         time.Time
}

// NewApproval checks an approval request: the Claude settings file of an "owner/name" repository, a SHA-256, 1 to
// MaxApprovedLines valid lines (repeats removed, sorted).
func NewApproval(projectID, repository, path, sha string, allow []string) (Approval, error) {
	switch {
	case !ValidRepository(repository):
		return Approval{}, &ValidationError{"repository", "invalid"}
	case path != ClaudeSettings:
		return Approval{}, &ValidationError{"path", "only " + ClaudeSettings}
	case !ValidHash(sha):
		return Approval{}, &ValidationError{"sha256", "invalid"}
	case len(allow) == 0:
		return Approval{}, &ValidationError{"allow", "required"}
	}
	ls := slices.Clone(allow)
	slices.Sort(ls)
	ls = slices.Compact(ls)
	if len(ls) > MaxApprovedLines {
		return Approval{}, &ValidationError{"allow", "too_many"}
	}
	for _, l := range ls {
		if Masked(l) {
			return Approval{}, &ValidationError{"allow", "secret"}
		}
		if !ValidLine(l) {
			return Approval{}, &ValidationError{"allow", "invalid"}
		}
	}
	return Approval{ProjectID: projectID, Repository: repository, Path: path, SHA256: sha, Allow: ls}, nil
}

// Offered checks the approval against what the runners reported: the repository's newest observation has the file with
// exactly this hash (else ErrStaleHash), and every line is one of that observation's dropped or approved lines and not
// masked (else ErrNotDropped) — the Owner can only approve what the file asks for now and the machine did not grant.
// Older observations, of other runners on other bases, offer nothing.
func (a Approval) Offered(obs []Observation) error {
	n, ok := newestOf(obs, a.Repository)
	if !ok || n.Hash(a.Path) != a.SHA256 {
		return ErrStaleHash
	}
	for _, l := range a.Allow {
		if Masked(l) || !slices.Contains(n.Dropped, l) && !slices.Contains(n.Approved, l) {
			return ErrNotDropped
		}
	}
	return nil
}

// newestOf is the repository's newest observation.
func newestOf(obs []Observation, repository string) (Observation, bool) {
	var newest *Observation
	for i := range obs {
		o := &obs[i]
		if o.Repository == repository && (newest == nil || o.SeenAt.After(newest.SeenAt)) {
			newest = o
		}
	}
	if newest == nil {
		return Observation{}, false
	}
	return *newest, true
}

// Current is the hash of the file at path in the repository's newest observation ("" when none has it). The newest
// observation decides, whichever runner made it: runners on different bases can make it flap, and an approval is then
// not sent until the newest observation has its hash again (fail closed).
func Current(obs []Observation, repository, path string) string {
	n, _ := newestOf(obs, repository)
	return n.Hash(path)
}

// Stale reports whether the approval's file has changed: the repository's newest observation has another hash (or no
// such file). Without any observation it is not known to be stale.
func (a Approval) Stale(obs []Observation) bool {
	if !slices.ContainsFunc(obs, func(o Observation) bool { return o.Repository == a.Repository }) {
		return false
	}
	return Current(obs, a.Repository, a.Path) != a.SHA256
}

// Sendable are the repository's approvals to send with an assignment: not stale. The runner checks the hash again
// against the file it reads, so a file that changed after the last observation is still never widened.
func Sendable(approvals []Approval, obs []Observation, repository string) []Approval {
	var out []Approval
	for _, a := range approvals {
		if a.Repository == repository && !a.Stale(obs) {
			out = append(out, a)
		}
	}
	return out
}

// DroppedLine is a repository allow line the newest observation dropped (or kept by an approval).
type DroppedLine struct {
	Line     string
	Approved bool     // the current approval names it
	Secret   bool     // masked for a secret: shown, never approved
	Runners  []string // the runners that reported it dropped or approved
}

// RepositoryView is a repository's settings as the panel shows them: from its newest observation, the files and what
// the repository narrows (Repo); the dropped lines of the current file content over all runners; the approval.
type RepositoryView struct {
	Repository string
	Files      []File
	Repo       Layer
	Dropped    []DroppedLine
	Approval   *Approval
	Stale      bool   // the approval is for another content of the file
	Mode       string // of the newest run: approvals apply only in safe mode
	More       int
	SeenAt     time.Time
}

// RunnerView is a runner's machine layer, from its newest observation in the project.
type RunnerView struct {
	RunnerID string
	Machine  Layer
	SeenAt   time.Time
}

// View builds the panel's view of a project's observations and approvals; repositories and runners sorted.
func View(obs []Observation, approvals []Approval) ([]RepositoryView, []RunnerView) {
	newest := map[string]Observation{}
	runners := map[string]Observation{}
	for _, o := range obs {
		if n, ok := newest[o.Repository]; !ok || o.SeenAt.After(n.SeenAt) {
			newest[o.Repository] = o
		}
		if n, ok := runners[o.RunnerID]; !ok || o.SeenAt.After(n.SeenAt) {
			runners[o.RunnerID] = o
		}
	}
	var repos []RepositoryView
	for name, n := range newest {
		v := RepositoryView{Repository: name, Files: n.Files, Repo: n.Repo, Mode: n.Mode, More: n.More, SeenAt: n.SeenAt}
		for i := range approvals {
			if a := approvals[i]; a.Repository == name && a.Path == ClaudeSettings {
				v.Approval, v.Stale = &a, a.Stale(obs)
			}
		}
		// The lines offered are the newest observation's; the runners named are those that reported the line for the
		// same content of the file.
		hash := n.Hash(ClaudeSettings)
		for _, l := range append(slices.Clone(n.Dropped), n.Approved...) {
			if slices.ContainsFunc(v.Dropped, func(d DroppedLine) bool { return d.Line == l }) {
				continue
			}
			d := DroppedLine{Line: l, Secret: Masked(l)}
			d.Approved = !d.Secret && v.Approval != nil && !v.Stale && slices.Contains(v.Approval.Allow, l)
			for _, o := range obs {
				if o.Repository == name && hash != "" && o.Hash(ClaudeSettings) == hash &&
					(slices.Contains(o.Dropped, l) || slices.Contains(o.Approved, l)) && !slices.Contains(d.Runners, o.RunnerID) {
					d.Runners = append(d.Runners, o.RunnerID)
				}
			}
			slices.Sort(d.Runners)
			v.Dropped = append(v.Dropped, d)
		}
		slices.SortFunc(v.Dropped, func(a, b DroppedLine) int { return strings.Compare(a.Line, b.Line) })
		repos = append(repos, v)
	}
	slices.SortFunc(repos, func(a, b RepositoryView) int { return strings.Compare(a.Repository, b.Repository) })
	var rs []RunnerView
	for id, o := range runners {
		rs = append(rs, RunnerView{RunnerID: id, Machine: o.Machine, SeenAt: o.SeenAt})
	}
	slices.SortFunc(rs, func(a, b RunnerView) int { return strings.Compare(a.RunnerID, b.RunnerID) })
	return repos, rs
}
