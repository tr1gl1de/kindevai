// Package app holds the runner's workspace use cases (KIN-29): prepare an attempt's git worktree (bare repository
// cache, step branch from the base, instruction manifest) and finish it (commit leftover work to the branch,
// report the changes against the base, remove the worktree but keep the branch).
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

var (
	// ErrBusy: another attempt holds the workspace (one writer per workspace).
	ErrBusy = errors.New("workspace is in use by another attempt")
	// ErrDiskFull: less free space than the configured minimum on the data dir's filesystem.
	ErrDiskFull = errors.New("not enough free disk space for a workspace")
)

// DefaultMaxPreparing bounds how many workspaces are prepared at once (KIN-71): each preparation may be a first
// clone of a large repository, which takes the network and the disk.
const DefaultMaxPreparing = 2

// Preparation phases, reported through Request.Progress (KIN-71).
const (
	PhaseQueued   = "queued"   // waiting for a preparation slot or for another preparation of the repository
	PhaseFetching = "fetching" // fetching the base into the repository's mirror
	PhaseCheckout = "checkout" // creating the worktree and scanning its instructions
)

// DefaultMinFree is the free space a workspace needs to be prepared: the "critical" threshold of KB KIN-A-26.
const DefaultMinFree = 2 << 30

// Message budgets: a workspace event body stays well below protocol.MaxBodyBytes.
const (
	instructionBudget = 40 << 10
	changesBudget     = 40 << 10
	entryOverhead     = 96 // JSON field names, hash, size, status
)

// Token is a short-lived git credential. It never formats in clear (logs, errors); Reveal hands it to the
// credential helper only.
type Token struct{ v string }

// NewToken wraps a token ("" for none: public repositories, local tests).
func NewToken(s string) Token { return Token{s} }

// Reveal returns the token.
func (t Token) Reveal() string { return t.v }

// Empty reports no token.
func (t Token) Empty() bool { return t.v == "" }

// String redacts the token.
func (Token) String() string { return "[redacted]" }

// GoString redacts the token.
func (Token) GoString() string { return "[redacted]" }

// Git is the git CLI (adapters/gitcli). Commands on a worktree name its administrative directory (admin) so they
// never follow a .git file the agent could have rewritten.
type Git interface {
	// FetchBase fetches branch base of repository into the bare cache mirror (created if missing) and returns the
	// commit it points to.
	FetchBase(ctx context.Context, mirror, repository, base string, tok Token) (string, error)
	// SyncBranch makes the cache's branch hold head, the published head of the remote branch (KIN-106): a branch
	// that already contains head is kept (this runner's own work on top of it); otherwise the remote branch is
	// fetched, must point at head, and the cache's branch (missing, or an ancestor of head) is set to it. A branch
	// that diverged from head, or a remote branch that moved away from it, is an error.
	SyncBranch(ctx context.Context, mirror, repository, branch, head string, tok Token) error
	// AddWorktree checks branch out in dir, creating it at baseSHA when it does not exist yet. It returns the
	// branch's fork point from the base (baseSHA for a new branch) and the worktree's administrative directory.
	AddWorktree(ctx context.Context, mirror, dir, branch, baseSHA string) (fork, admin string, err error)
	// Exists reports whether dir is already there, left by an earlier attempt; AddWorktree then reuses it.
	Exists(dir string) bool
	// Snapshot commits uncommitted work in the worktree (hooks disabled) and returns HEAD.
	Snapshot(ctx context.Context, admin, dir, message string, who domain.Identity) (string, error)
	// Head returns the worktree's HEAD commit without committing anything.
	Head(ctx context.Context, admin string) (string, error)
	// Diff lists the paths changed between two commits.
	Diff(ctx context.Context, admin, from, to string) ([]domain.Change, error)
	// Changes lists the paths the worktree (untracked files included) changed against base, read-only.
	Changes(ctx context.Context, admin, dir, base string) ([]domain.Change, error)
	// Patch is the unified diff from..to (commits), at most limit bytes (cut: there was more; KIN-35 review).
	Patch(ctx context.Context, admin, from, to string, limit int) (string, bool, error)
	// RemoveWorktree removes the worktree; the branch stays in the mirror.
	RemoveWorktree(ctx context.Context, mirror, dir string) error
	// DeleteBranch removes a branch no worktree has checked out from the mirror.
	DeleteBranch(ctx context.Context, mirror, branch string) error
	// Push publishes commit sha of the mirror to branch of repository, fast-forward only (KIN-36).
	Push(ctx context.Context, mirror, repository, branch, sha string, tok Token) error
}

// IndexUnlocker is implemented by a Git that drops a worktree's stale index lock: a git killed while writing the index
// leaves it, and every later add, commit or merge there fails. It is called while the worktree's writer lock is held
// and after the attempt's process group was killed. That is all the guarantee there is: a process that left the group
// (setsid) or a web terminal's shell does not take the lock, and git has no portable way to tell its lock from a dead
// one's, so such a git writing at that very moment would lose its lock.
type IndexUnlocker interface {
	UnlockIndex(admin string) error
}

func (m *Manager) unlockIndex(admin string) error {
	u, ok := m.Git.(IndexUnlocker)
	if !ok {
		return nil
	}
	if err := u.UnlockIndex(admin); err != nil {
		return fmt.Errorf("removing the stale index lock: %w", err)
	}
	return nil
}

// Settler is implemented by a Git that drops what an earlier attempt left half done in a worktree (a merge, unmerged
// paths), so that no conflict marker is ever committed. The files as they were are kept outside the branch.
type Settler interface {
	Settle(ctx context.Context, admin, dir string) (Dropped, error)
}

// Dropped is what a Settler dropped: Ref keeps the files as they were ("": there was nothing to drop); Restored: the
// changes outside the merge are back in the worktree.
type Dropped struct {
	Ref      string
	Restored bool
}

// saveLeftover commits what an earlier attempt left in a reused worktree to its branch (KIN-635): from here on nothing
// this preparation does (a merge, dropping it, a read-only attempt's end) can lose it. Work git cannot commit (a nested
// repository, an unreadable file) refuses the preparation, the worktree untouched; with mayStart it only warns, so
// the attempt starts on the files as they are and its agent can repair them.
func (m *Manager) saveLeftover(ctx context.Context, meta Meta, who domain.Identity, mayStart bool) error {
	if err := m.unlockIndex(meta.Admin); err != nil {
		return err
	}
	if st, ok := m.Git.(Settler); ok {
		d, err := st.Settle(ctx, meta.Admin, meta.Dir)
		if d.Ref != "" {
			m.logger().Warn("dropped a half-done merge left in the worktree; its files are kept under a rescue ref",
				"step", meta.Step, "ref", d.Ref, "mirror", meta.Mirror, "otherChangesRestored", d.Restored)
		}
		if err != nil {
			return fmt.Errorf("dropping a half-done merge: %w", err)
		}
	}
	_, err := m.Git.Snapshot(ctx, meta.Admin, meta.Dir, meta.CommitMessage, who)
	if err != nil && mayStart && ctx.Err() == nil {
		m.logger().Warn("the earlier attempt's work cannot be committed; starting on the worktree as it is",
			"step", meta.Step, "err", err)
		return nil
	}
	return err
}

// dropMerge sets a worktree back to its head before the preparation's merge, after that merge or a later step of the
// preparation failed (also by a cancelled ctx). Best effort: the next attempt settles what stays.
func (m *Manager) dropMerge(ctx context.Context, meta Meta) {
	if mg, ok := m.Git.(Merger); ok && m.unlockIndex(meta.Admin) == nil {
		_ = mg.AbortMerge(context.WithoutCancel(ctx), meta.Admin, meta.Dir, meta.PreMerge)
	}
}

// Rewriter is implemented by a Git that puts the attempt's commits in the commit identity's name (KIN-438).
type Rewriter interface {
	// Rewrite recreates, by who, the commits of HEAD not reachable from exclude whose author or committer is someone
	// else or whose message credits someone else (domain.CleanMessage), and moves the branch to the new head (KIN-438).
	Rewrite(ctx context.Context, admin, dir string, exclude []string, who domain.Identity) (string, error)
}

// Merger is implemented by a Git that merges the integration branch into a work branch (KIN-389). Every method works
// on the attempt's worktree through its administrative directory.
type Merger interface {
	// Merge merges commit into the worktree's branch without committing (never a rebase) and returns the conflicts.
	Merge(ctx context.Context, admin, dir, commit string) ([]domain.Conflict, error)
	// Merging reports a merge in progress (MERGE_HEAD).
	Merging(ctx context.Context, admin string) bool
	// Unresolved returns those of files that are not resolved yet.
	Unresolved(ctx context.Context, admin, dir string, files []string) ([]string, error)
	// ConcludeMerge commits a merge in progress as the merge commit.
	ConcludeMerge(ctx context.Context, admin, dir, message string, who domain.Identity) error
	// AbortMerge drops a merge in progress and sets the worktree's branch back to head.
	AbortMerge(ctx context.Context, admin, dir, head string) error
	// Contains reports whether head contains commit.
	Contains(ctx context.Context, admin, commit, head string) bool
	// MergeContext is both sides of the conflicted files for the agent: commits and the combined diff, at most limit bytes.
	MergeContext(ctx context.Context, admin, dir string, files []string, limit int) (string, error)
}

// LeakScanner is implemented by a Git that can check a work branch for copies of given files (KIN-229).
type LeakScanner interface {
	// Leaks returns the paths of files head added or changed since its merge base with base (a branch of the
	// repository) whose content is one of files.
	Leaks(ctx context.Context, mirror, base, head string, files []domain.FileDigest) ([]string, error)
}

// SettingsReader is implemented by a Git that reads files of a commit of the cache (KIN-423).
type SettingsReader interface {
	// ReadSettings reads paths from commit: regular files of at most limit bytes, one entry per path, in order.
	ReadSettings(ctx context.Context, mirror, commit string, paths []string, limit int) ([]domain.SettingsFile, error)
}

// Scanner discovers instruction files below a worktree without following symlinks out of it.
type Scanner interface {
	Scan(dir string) (files []domain.Instruction, truncated bool, err error)
}

// Meta is the on-disk record of a prepared workspace; it outlives a runner restart, so the attempt's end is
// reported and the worktree removed by the next runner process.
type Meta struct {
	Step         string               `json:"step"`
	Fence        int64                `json:"fence"`
	Repository   string               `json:"repository"`
	Branch       string               `json:"branch"`
	Base         string               `json:"base"`
	BaseSHA      string               `json:"baseSha"`
	Mirror       string               `json:"mirror"`
	Dir          string               `json:"dir"`
	Admin        string               `json:"admin"`
	Instructions []domain.Instruction `json:"instructions"`
	// ReadOnly: a reviewer's workspace (KIN-35). Its end commits nothing: whatever it wrote is discarded with the
	// worktree, so the work branch keeps the reviewed head.
	ReadOnly bool `json:"readOnly,omitempty"`
	// The merge of the integration branch (KIN-389): MergeInto is the commit merged into the branch, PreMerge the
	// branch's head before it and Conflicts the paths git could not merge (all of them, for the end's check).
	MergeInto string   `json:"mergeInto,omitempty"`
	PreMerge  string   `json:"preMerge,omitempty"`
	Conflicts []string `json:"conflicts,omitempty"`
	// MergePending: the preparation had not finished its merge when this was recorded (KIN-635).
	MergePending bool `json:"mergePending,omitempty"`
	// CommitMessage is the message of the commit of work the agent left uncommitted (KIN-438, domain.CommitMessage).
	CommitMessage string `json:"commitMessage,omitempty"`
	// Identity is who the attempt's commits are by (KIN-438); StartSHA the branch's head when the attempt began and
	// Published its published head: commits reachable from either are never rewritten.
	Identity  *IdentityMeta `json:"identity,omitempty"`
	StartSHA  string        `json:"startSha,omitempty"`
	Published string        `json:"published,omitempty"`
}

// IdentityMeta is the stored domain.Identity.
type IdentityMeta struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// who is the attempt's commit identity (NeutralIdentity for a workspace recorded without one).
func (m Meta) who() domain.Identity {
	if m.Identity == nil {
		return domain.NeutralIdentity
	}
	return domain.Effective(domain.Identity{Name: m.Identity.Name, Email: m.Identity.Email}, domain.Identity{})
}

// Store is the workspace layout under the runner data dir (adapters/fsstore).
type Store interface {
	MirrorPath(owner, name string) string
	WorktreePath(owner, name, leaf string) string
	// Lock takes the exclusive writer lock of a workspace (ErrBusy when it is held).
	Lock(dir string) (unlock func(), err error)
	SaveMeta(m Meta) error
	LoadMeta(step string, fence int64) (Meta, bool, error)
	DeleteMeta(step string, fence int64) error
	// Free is the space available to the runner on the data dir's filesystem.
	Free() (uint64, error)
}

// Request is an attempt's workspace.
type Request struct {
	Step       string
	Fence      int64
	Task       string
	Repository string
	Base       string
	Token      Token
	ReadOnly   bool // a reviewer's workspace: Finish commits nothing (KIN-35)
	// BranchHead is the published head of the step's work branch (a CI fix round, KIN-106): the worktree continues
	// from it even when this runner's cache does not hold the branch (another runner did the earlier work) or holds
	// an older copy of it. Empty: the branch is this runner's own (or new, from the base).
	BranchHead string
	// Merge: merge the base's head into the branch after checking it out (a conflict resolution's implementer,
	// KIN-389); the conflicts are left in the worktree and the base's head becomes the attempt's base.
	Merge bool
	// CommitMessage is the neutral message of the commit of work the agent leaves uncommitted (KIN-438): untrusted,
	// bounded by domain.CommitMessage.
	CommitMessage string
	// Identity is who the attempt's commits are by (KIN-438, domain.Effective); an invalid one is NeutralIdentity.
	Identity domain.Identity
	// Progress, when set, gets the preparation's phases (Phase*) as it reaches them.
	Progress func(phase string)
}

func (r Request) progress(phase string) {
	if r.Progress != nil {
		r.Progress(phase)
	}
}

// Prepared is a ready worktree.
type Prepared struct {
	Dir                   string
	Repository            string
	Branch                string
	Base                  string
	BaseSHA               string
	Instructions          []domain.Instruction
	InstructionsTruncated bool
	// Merge is the merge of the base's head into the branch (Request.Merge), nil otherwise.
	Merge *MergeReport
	// Settings are the repository's agent settings files at the base's head (domain.SettingsPaths, KIN-423): untrusted,
	// sanitised by the session context. Nil when the Git cannot read them.
	Settings []domain.SettingsFile
	// Admin is the worktree's administrative directory in the mirror (KIN-488): the agent's git is pinned to it.
	Admin string
}

// MergeReport is what the merge of the integration branch left (KIN-389): Into the merged commit, Conflicts the
// paths git could not merge (at most domain.MaxConflicts; Total counts all).
type MergeReport struct {
	Into      string
	Conflicts []domain.Conflict
	Total     int
}

// MergeOutcome is how an attempt that merged the integration branch ended: Into is the merged commit when the
// attempt's head contains it (the merge was concluded), Unresolved the conflicted paths still unresolved (the merge
// was then dropped and the branch set back to its head before it).
type MergeOutcome struct {
	Into       string
	Unresolved []string
}

// Result is what an attempt changed.
type Result struct {
	Branch              string
	BaseSHA             string
	HeadSHA             string
	Files               []domain.Change
	Total               int
	Truncated           bool
	InstructionsChanged []domain.InstructionChange
	Merge               *MergeOutcome // set for an attempt that merged the integration branch (KIN-389)
}

// Manager prepares and finishes workspaces.
type Manager struct {
	Git     Git
	Scanner Scanner
	Store   Store
	MinFree uint64 // free space needed to prepare one (0: none)
	// MaxPreparing bounds the preparations running at once (DefaultMaxPreparing when zero); more wait, queued.
	MaxPreparing int
	// ReadsTimeout bounds PrepareReads (DefaultReadsTimeout when zero).
	ReadsTimeout time.Duration
	// ReadsMemory bounds each git command that copies another repository (zero: the git adapter's default).
	ReadsMemory int64
	Logger      *slog.Logger // nil: discarded

	mu   sync.Mutex
	held map[string]func() // step/fence → unlock
	// Per mirror: fetches holds one fetch at a time (it can take long: a first clone); worktrees one worktree add or
	// remove at a time (fast: an attempt's end never waits for another attempt's fetch).
	fetches    map[string]chan struct{}
	worktrees  map[string]chan struct{}
	once       sync.Once
	slots      chan struct{}
	packs      sync.Mutex        // what is kept and epochs; held only briefly (readscache.go)
	epochs     map[string]uint64 // project → times it was told to forget its packs
	trashing   sync.Mutex        // held while the trash is emptied
	trashAsked atomic.Bool       // someone waits to empty it
	using      map[string]int    // mirror → preparations and pushes using it (a prune keeps it, KIN-168)
}

// acquire takes a token of sem (a buffered channel used as a lock or semaphore), reporting queued first when it
// has to wait; it gives up when ctx ends.
func acquire(ctx context.Context, sem chan struct{}, r Request, queued *bool) (release func(), err error) {
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	default:
	}
	if !*queued {
		*queued = true
		r.progress(PhaseQueued)
	}
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *Manager) slotSem() chan struct{} {
	m.once.Do(func() {
		n := m.MaxPreparing
		if n <= 0 {
			n = DefaultMaxPreparing
		}
		m.slots = make(chan struct{}, n)
	})
	return m.slots
}

// mirrorSem returns the mirror's lock in locks (created on first use).
func (m *Manager) mirrorSem(locks *map[string]chan struct{}, mirror string) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if *locks == nil {
		*locks = map[string]chan struct{}{}
	}
	k := mirrorKey(mirror)
	sem, ok := (*locks)[k]
	if !ok {
		sem = make(chan struct{}, 1)
		(*locks)[k] = sem
	}
	return sem
}

// removeWorktree removes a worktree under the mirror's worktree lock (worktree bookkeeping lives in the mirror);
// the lock is only held for worktree add/remove, never across a fetch.
func (m *Manager) removeWorktree(mirror, dir string) error {
	queued := true // nothing to report
	release, _ := acquire(context.Background(), m.mirrorSem(&m.worktrees, mirror), Request{}, &queued)
	defer release()
	return m.Git.RemoveWorktree(context.Background(), mirror, dir)
}

func key(step string, fence int64) string { return fmt.Sprintf("%s/%d", step, fence) }

// Prepare creates the attempt's worktree on feature/<task>--<step> from origin/<base>.
func (m *Manager) Prepare(ctx context.Context, r Request) (Prepared, error) {
	owner, name, err := domain.SplitRepository(r.Repository)
	if err != nil {
		return Prepared{}, err
	}
	if err := domain.CheckBase(r.Base); err != nil {
		return Prepared{}, err
	}
	branch, err := domain.WorkBranch(r.Task, r.Step)
	if err != nil {
		return Prepared{}, err
	}
	free, err := m.Store.Free()
	if err == nil && free < m.MinFree { // what is kept for reading gives way first
		m.trimPacks(0)
		free, err = m.Store.Free()
	}
	if err != nil {
		return Prepared{}, fmt.Errorf("measuring free disk space: %w", err)
	} else if free < m.MinFree {
		return Prepared{}, fmt.Errorf("%w: %d MiB free, %d MiB needed", ErrDiskFull, free>>20, m.MinFree>>20)
	}
	leaf, _ := domain.Leaf(r.Task, r.Step) // valid: WorkBranch checked it
	mirror, dir := m.Store.MirrorPath(owner, name), m.Store.WorktreePath(owner, name, leaf)
	defer m.use(mirror)()
	unlock, err := m.Store.Lock(dir)
	if err != nil {
		return Prepared{}, err
	}
	p, err := m.prepare(ctx, r, branch, mirror, dir)
	if err != nil {
		unlock()
		return Prepared{}, err
	}
	m.mu.Lock()
	if m.held == nil {
		m.held = map[string]func(){}
	}
	m.held[key(r.Step, r.Fence)] = unlock
	m.mu.Unlock()
	return p, nil
}

// prepare runs within a preparation slot; the fetch under the mirror's fetch lock, worktree add under its worktree
// lock.
// Cancelling ctx stops a waiting preparation at once and a running git command (its process is killed).
func (m *Manager) prepare(ctx context.Context, r Request, branch, mirror, dir string) (Prepared, error) {
	queued := false
	releaseSlot, err := acquire(ctx, m.slotSem(), r, &queued)
	if err != nil {
		return Prepared{}, err
	}
	defer releaseSlot()
	reused := m.Git.Exists(dir) // the caller holds dir's lock: nothing else creates or removes it
	fork, admin, tip, err := m.checkout(ctx, r, branch, mirror, dir, &queued)
	if err != nil {
		return Prepared{}, err
	}
	meta := Meta{Step: r.Step, Fence: r.Fence, Repository: r.Repository, Branch: branch, Base: r.Base,
		Mirror: mirror, Dir: dir, Admin: admin, ReadOnly: r.ReadOnly,
		CommitMessage: domain.CommitMessage(r.CommitMessage), Published: r.BranchHead}
	// A failed preparation removes the worktree only if it created it (KIN-635). A reused one is kept, without the
	// preparation's merge. The record goes either way, so releasing the failed attempt never touches the kept worktree.
	discard := func() {
		switch {
		case !reused:
			_ = m.removeWorktree(mirror, dir)
		case meta.PreMerge != "":
			m.dropMerge(ctx, meta)
		}
		_ = m.Store.DeleteMeta(r.Step, r.Fence)
	}
	who := domain.Effective(r.Identity, domain.Identity{})
	meta.Identity = &IdentityMeta{Name: who.Name, Email: who.Email}
	if reused {
		if err := m.saveLeftover(ctx, meta, who, !r.Merge && !r.ReadOnly); err != nil {
			discard()
			return Prepared{}, fmt.Errorf("saving the earlier attempt's work: %w", err)
		}
	}
	if !r.ReadOnly {
		if meta.StartSHA, err = m.Git.Head(ctx, admin); err != nil {
			discard()
			return Prepared{}, fmt.Errorf("reading the branch: %w", err)
		}
	}
	var merged *MergeReport
	if r.Merge && r.ReadOnly {
		discard()
		return Prepared{}, fmt.Errorf("%w: a read-only workspace merges nothing", ErrCannotMerge)
	}
	if r.Merge {
		if merged, err = m.merge(ctx, &meta, tip); err != nil {
			discard()
			return Prepared{}, err
		}
		fork = tip // the changes are the work against the integration branch's head it now contains
	}
	settings := m.readSettings(ctx, mirror, tip)
	files, truncated, err := m.Scanner.Scan(dir)
	if err == nil {
		meta.BaseSHA, meta.Instructions, meta.MergePending = fork, files, false
		err = m.Store.SaveMeta(meta)
	}
	if err != nil {
		discard()
		return Prepared{}, fmt.Errorf("recording the workspace: %w", err)
	}
	fitted, cut := domain.Fit(files, func(i domain.Instruction) int { return len(i.Path) + entryOverhead }, instructionBudget)
	return Prepared{Dir: dir, Admin: admin, Repository: r.Repository, Branch: branch, Base: r.Base, BaseSHA: fork,
		Instructions: fitted, InstructionsTruncated: truncated || cut, Merge: merged, Settings: settings}, nil
}

// readSettings reads the repository's settings files from the base's head tip, never from the worktree (KIN-423). A
// failure reports every file unreadable: the attempt runs without the repository's narrowing, never with more.
func (m *Manager) readSettings(ctx context.Context, mirror, tip string) []domain.SettingsFile {
	sr, ok := m.Git.(SettingsReader)
	if !ok {
		return nil
	}
	files, err := sr.ReadSettings(ctx, mirror, tip, domain.SettingsPaths, domain.MaxSettingsFile)
	if err != nil {
		files = files[:0]
		for _, p := range domain.SettingsPaths {
			files = append(files, domain.SettingsFile{Path: p, Present: true, Problem: domain.SettingsUnreadable})
		}
	}
	return files
}

// ErrCannotMerge: the runner's git cannot merge the integration branch (KIN-389).
var ErrCannotMerge = errors.New("this runner cannot merge the integration branch")

// merge merges the base's head tip into the worktree's branch (KIN-389), recording it in meta.
func (m *Manager) merge(ctx context.Context, meta *Meta, tip string) (*MergeReport, error) {
	mg, ok := m.Git.(Merger)
	if !ok {
		return nil, ErrCannotMerge
	}
	head, err := m.Git.Head(ctx, meta.Admin)
	if err != nil {
		return nil, fmt.Errorf("reading the branch before the merge: %w", err)
	}
	// Recorded before the merge: whoever finishes the workspace (a restarted runner too) knows where to set it back.
	meta.MergeInto, meta.PreMerge, meta.BaseSHA, meta.MergePending = tip, head, tip, true
	if err := m.Store.SaveMeta(*meta); err != nil {
		return nil, fmt.Errorf("recording the workspace: %w", err)
	}
	conflicts, err := mg.Merge(ctx, meta.Admin, meta.Dir, tip)
	if err != nil {
		return nil, fmt.Errorf("merging %s into %s: %w", meta.Base, meta.Branch, err)
	}
	for _, c := range conflicts[:min(len(conflicts), domain.MaxConflicts)] {
		meta.Conflicts = append(meta.Conflicts, c.Path)
	}
	shown := conflicts[:min(len(conflicts), domain.MaxConflicts)]
	return &MergeReport{Into: tip, Conflicts: shown, Total: len(conflicts)}, nil
}

// MergeContext is both sides of an attempt's conflicted files for its agent's prompt (KIN-389), at most limit bytes;
// "" for an attempt that merged nothing or has no conflicts.
func (m *Manager) MergeContext(ctx context.Context, step string, fence int64, limit int) (string, error) {
	meta, ok, err := m.Store.LoadMeta(step, fence)
	if err != nil || !ok || meta.MergeInto == "" || len(meta.Conflicts) == 0 {
		return "", err
	}
	mg, ok := m.Git.(Merger)
	if !ok {
		return "", ErrCannotMerge
	}
	return mg.MergeContext(ctx, meta.Admin, meta.Dir, meta.Conflicts, limit)
}

// MergeMessage is the message of the merge commit of a conflict resolution (KIN-389).
const MergeMessage = "Merge %s into %s"

// finishMerge ends an attempt's merge of the integration branch before its work is saved: unresolved conflicts drop
// the merge and set the branch back to its head before it (nothing half-merged is ever kept); otherwise a merge still
// in progress is committed. The outcome says whether the branch now contains the merged commit.
func (m *Manager) finishMerge(ctx context.Context, meta Meta) (*MergeOutcome, error) {
	if meta.MergeInto == "" || meta.ReadOnly {
		return nil, nil
	}
	mg, ok := m.Git.(Merger)
	if !ok {
		return nil, ErrCannotMerge
	}
	if meta.MergePending { // the runner stopped while preparing: the attempt never ran, its merge may be half done
		if err := mg.AbortMerge(ctx, meta.Admin, meta.Dir, meta.PreMerge); err != nil {
			return nil, fmt.Errorf("dropping the interrupted merge: %w", err)
		}
		return &MergeOutcome{}, nil
	}
	unresolved, err := mg.Unresolved(ctx, meta.Admin, meta.Dir, meta.Conflicts)
	if err != nil {
		return nil, fmt.Errorf("checking the conflicts: %w", err)
	}
	if len(unresolved) > 0 {
		if err := mg.AbortMerge(ctx, meta.Admin, meta.Dir, meta.PreMerge); err != nil {
			return nil, fmt.Errorf("dropping the unresolved merge: %w", err)
		}
		return &MergeOutcome{Unresolved: unresolved[:min(len(unresolved), domain.MaxConflicts)]}, nil
	}
	if err := mg.ConcludeMerge(ctx, meta.Admin, meta.Dir, fmt.Sprintf(MergeMessage, meta.Base, meta.Branch), meta.who()); err != nil {
		return nil, fmt.Errorf("committing the merge: %w", err)
	}
	head, err := m.Git.Head(ctx, meta.Admin)
	if err != nil {
		return nil, err
	}
	if !mg.Contains(ctx, meta.Admin, meta.MergeInto, head) {
		// The agent dropped the merge (merge --abort, reset): nothing of the attempt is kept, the branch is set back.
		if err := mg.AbortMerge(ctx, meta.Admin, meta.Dir, meta.PreMerge); err != nil {
			return nil, fmt.Errorf("setting the branch back: %w", err)
		}
		return &MergeOutcome{}, nil
	}
	return &MergeOutcome{Into: meta.MergeInto}, nil
}

// checkout fetches the base and creates the worktree, each under its mirror lock; tip is the base's head.
func (m *Manager) checkout(ctx context.Context, r Request, branch, mirror, dir string, queued *bool) (fork, admin, tip string, err error) {
	release, err := acquire(ctx, m.mirrorSem(&m.fetches, mirror), r, queued)
	if err != nil {
		return "", "", "", err
	}
	r.progress(PhaseFetching)
	sha, err := m.Git.FetchBase(ctx, mirror, r.Repository, r.Base, r.Token)
	if err != nil {
		release()
		return "", "", "", fmt.Errorf("fetching %s of %s: %w", r.Base, r.Repository, err)
	}
	if r.BranchHead != "" {
		err = m.Git.SyncBranch(ctx, mirror, r.Repository, branch, r.BranchHead, r.Token)
	}
	release()
	if err != nil {
		return "", "", "", fmt.Errorf("continuing %s from its published head %s: %w", branch, r.BranchHead, err)
	}
	if release, err = acquire(ctx, m.mirrorSem(&m.worktrees, mirror), r, queued); err != nil {
		return "", "", "", err
	}
	r.progress(PhaseCheckout)
	fork, admin, err = m.Git.AddWorktree(ctx, mirror, dir, branch, sha)
	release()
	if err != nil {
		return "", "", "", fmt.Errorf("creating the worktree: %w", err)
	}
	return fork, admin, sha, nil
}

// Changes reports what a running attempt changed so far (KIN-51): the worktree against the base, untracked files
// included, without committing; HeadSHA is empty. It returns nil for an attempt whose workspace this process does
// not hold (not prepared here, or already finished). Call it only while the attempt is not being finished.
func (m *Manager) Changes(ctx context.Context, step string, fence int64) (*Result, error) {
	m.mu.Lock()
	_, held := m.held[key(step, fence)]
	m.mu.Unlock()
	if !held {
		return nil, nil
	}
	meta, ok, err := m.Store.LoadMeta(step, fence)
	if err != nil || !ok {
		return nil, err
	}
	files, err := m.Git.Changes(ctx, meta.Admin, meta.Dir, meta.BaseSHA)
	if err != nil {
		return nil, fmt.Errorf("listing changed files: %w", err)
	}
	fitted, cut := domain.Fit(files, func(c domain.Change) int { return len(c.Path) + entryOverhead }, changesBudget)
	return &Result{Branch: meta.Branch, BaseSHA: meta.BaseSHA, Files: fitted, Total: len(files), Truncated: cut}, nil
}

// Diff is the diff from..to in the attempt's workspace (a reviewer's work to review, KIN-35), at most limit bytes.
// It fails for an attempt whose workspace this process does not hold.
func (m *Manager) Diff(ctx context.Context, step string, fence int64, from, to string, limit int) (string, bool, error) {
	m.mu.Lock()
	_, held := m.held[key(step, fence)]
	m.mu.Unlock()
	meta, ok, err := m.Store.LoadMeta(step, fence)
	switch {
	case err != nil:
		return "", false, err
	case !held || !ok:
		return "", false, fmt.Errorf("no workspace for attempt %s", key(step, fence))
	}
	return m.Git.Patch(ctx, meta.Admin, from, to, limit)
}

// attribute puts the attempt's own commits in its commit identity's name (KIN-438): never one reachable from the
// branch's head at the attempt's start, its published head, the base or the merged integration branch.
func (m *Manager) attribute(ctx context.Context, meta Meta, head string) (string, error) {
	rw, ok := m.Git.(Rewriter)
	if !ok {
		return head, nil
	}
	var exclude []string
	for _, x := range []string{meta.StartSHA, meta.Published, meta.BaseSHA, meta.MergeInto} {
		if x != "" && !slices.Contains(exclude, x) {
			exclude = append(exclude, x)
		}
	}
	if len(exclude) == 0 {
		return head, nil // nothing tells the attempt's own commits apart
	}
	next, err := rw.Rewrite(ctx, meta.Admin, meta.Dir, exclude, meta.who())
	if err != nil {
		return "", fmt.Errorf("putting the attempt's commits in the commit identity's name: %w", err)
	}
	return next, nil
}

// Finish reports what the attempt changed and removes its worktree (the branch keeps the work). It returns nil
// for an attempt without a workspace or one already finished. On an error the worktree is kept (never delete
// work that was not saved to the branch).
func (m *Manager) Finish(ctx context.Context, step string, fence int64) (*Result, error) {
	m.removeReads(step, fence) // first: they go whatever becomes of the worktree
	meta, ok, err := m.Store.LoadMeta(step, fence)
	if err != nil || !ok {
		return nil, err
	}
	m.mu.Lock()
	unlock, held := m.held[key(step, fence)]
	delete(m.held, key(step, fence))
	m.mu.Unlock()
	if !held { // prepared by an earlier runner process
		if unlock, err = m.Store.Lock(meta.Dir); err != nil {
			return nil, err
		}
	}
	defer unlock()
	if err := m.unlockIndex(meta.Admin); err != nil {
		return nil, err
	}
	after, _, err := m.Scanner.Scan(meta.Dir)
	if err != nil {
		return nil, fmt.Errorf("scanning instructions: %w", err)
	}
	merged, err := m.finishMerge(ctx, meta)
	if err != nil {
		return nil, err
	}
	if merged != nil && merged.Into == "" {
		meta.BaseSHA = meta.PreMerge // set back: nothing of the attempt is left to report against the merged commit
	}
	var head string
	if meta.ReadOnly {
		head, err = m.Git.Head(ctx, meta.Admin)
	} else {
		head, err = m.Git.Snapshot(ctx, meta.Admin, meta.Dir, domain.CommitMessage(meta.CommitMessage), meta.who())
		if err == nil {
			head, err = m.attribute(ctx, meta, head)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("saving the attempt's work to %s: %w", meta.Branch, err)
	}
	files, err := m.Git.Diff(ctx, meta.Admin, meta.BaseSHA, head)
	if err != nil {
		return nil, fmt.Errorf("listing changed files: %w", err)
	}
	if err := m.removeWorktree(meta.Mirror, meta.Dir); err != nil {
		return nil, fmt.Errorf("removing the worktree: %w", err)
	}
	if err := m.Store.DeleteMeta(step, fence); err != nil {
		return nil, err
	}
	// A project chat gets a branch per message and never writes to it (KIN-640): it goes with the worktree.
	if meta.ReadOnly && protocol.IsProjectChatTask(strings.TrimPrefix(meta.Branch, domain.WorkBranchPrefix)) {
		_ = m.Git.DeleteBranch(context.Background(), meta.Mirror, meta.Branch) // left behind, it is only a ref
	}
	fitted, cut := domain.Fit(files, func(c domain.Change) int { return len(c.Path) + entryOverhead }, changesBudget)
	ichanged, _ := domain.Fit(domain.InstructionChanges(meta.Instructions, after),
		func(c domain.InstructionChange) int { return len(c.Path) + 2*entryOverhead }, instructionBudget/4)
	return &Result{Branch: meta.Branch, BaseSHA: meta.BaseSHA, HeadSHA: head, Files: fitted, Total: len(files),
		Truncated: cut, InstructionsChanged: ichanged, Merge: merged}, nil
}

// PushRequest asks to publish a step's work branch (KIN-36): Head is the commit the review approved.
type PushRequest struct {
	Step       string
	Task       string
	Repository string
	Head       string
	Token      Token
	// Forbidden are files the work must not contain (KIN-229: the task's plan chat attachments), checked in what
	// Head changed since its merge base with Base (the repository's integration branch) before anything is pushed.
	Base      string
	Forbidden []domain.FileDigest
}

// ErrAttachmentInWork: the work branch contains a copy of a plan chat attachment of the task (KIN-229).
var ErrAttachmentInWork = errors.New("the work contains a copy of a plan chat attachment of this task")

// checkLeaks refuses a push whose work contains one of r.Forbidden (KIN-229). A Git that cannot check, or a
// request without a base to check against, refuses too: an unchecked push could publish an attachment.
func (m *Manager) checkLeaks(ctx context.Context, mirror string, r PushRequest) error {
	if len(r.Forbidden) == 0 {
		return nil
	}
	ls, ok := m.Git.(LeakScanner)
	if !ok || r.Base == "" {
		return fmt.Errorf("%w: this runner cannot check the work for attachments", ErrAttachmentInWork)
	}
	paths, err := ls.Leaks(ctx, mirror, r.Base, r.Head, r.Forbidden)
	if err != nil {
		return fmt.Errorf("checking the work for attachments: %w", err)
	}
	if len(paths) > 0 {
		const shown = 5
		list := strings.Join(paths[:min(len(paths), shown)], ", ")
		if len(paths) > shown {
			list += fmt.Sprintf(" and %d more", len(paths)-shown)
		}
		return fmt.Errorf("%w: %s; remove it from the branch (attachments are untrusted data, never committed)",
			ErrAttachmentInWork, list)
	}
	return nil
}

// Push publishes the step's work branch (feature/<task>--<step>) at r.Head from the repository cache to the
// repository, fast-forward only. It returns the branch. The branch is derived here, never taken from the request,
// so a push can only ever target the step's own feature branch.
func (m *Manager) Push(ctx context.Context, r PushRequest) (string, error) {
	owner, name, err := domain.SplitRepository(r.Repository)
	if err != nil {
		return "", err
	}
	branch, err := domain.WorkBranch(r.Task, r.Step)
	if err != nil {
		return "", err
	}
	mirror := m.Store.MirrorPath(owner, name)
	defer m.use(mirror)()
	queued := true // nothing to report
	release, err := acquire(ctx, m.mirrorSem(&m.fetches, mirror), Request{}, &queued)
	if err != nil {
		return "", err
	}
	defer release()
	if err := m.checkLeaks(ctx, mirror, r); err != nil {
		return "", err
	}
	if err := m.Git.Push(ctx, mirror, r.Repository, branch, r.Head, r.Token); err != nil {
		return "", fmt.Errorf("pushing %s: %w", branch, err)
	}
	return branch, nil
}
