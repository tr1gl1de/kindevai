package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Copies of the project's other repositories for reading (KIN-329). They live outside the attempt's state directory and
// worktree, which the agent may write, and are removed with the attempt. Nothing here fails the attempt: a repository that
// cannot be had is reported as missing.

// DefaultReadsTimeout bounds fetching all of an attempt's repositories for reading.
const DefaultReadsTimeout = 5 * time.Minute

// readsAtOnce is how many of them are fetched at the same time.
const readsAtOnce = 2

// tipsAtOnce is how many remotes are asked at the same time whether a kept repository changed: that is only waiting.
const tipsAtOnce = 8

// Why a repository is missing.
var (
	ErrFetch       = errors.New("git could not fetch the repository")
	ErrNotExported = errors.New("the repository cannot be copied for reading")
	errBadReadsDir = errors.New("the runner's data directory has a path that cannot be given to the AI CLI")
)

// Read is a repository to copy; Missing says that the Control Plane already gave it up.
type Read struct {
	Repository string
	Base       string
	Token      Token
	Missing    string
}

// ReadCopy is a repository's copy in Dir, or why (Err; Missing as asked) there is none.
type ReadCopy struct {
	Repository string
	Branch     string
	SHA        string
	Dir        string
	LeftOut    int
	Missing    string
	Err        error
}

// ExportRequest asks for the files of Base's tip in Dir. Scratch is a directory for the temporary repository. Check is called
// with the size of what is downloaded so far, Reserve with the size and number of the files before they are written; an error stops
// the export.
type ExportRequest struct {
	Repository string
	Base       string
	Token      Token
	Scratch    string
	Dir        string
	Check      func(downloaded int64) error
	Reserve    func(size int64, files int) error
	Memory     int64 // bytes one git command may take; 0: the adapter's default
	// Kept is what an earlier attempt downloaded, when there is something (Pack not nil; Export closes it), and Tip the commit
	// the remote named for Base just now (Exporter.Tip). Nothing in the pack is believed: it only saves downloading the objects
	// Tip leads to. When it does not help, Drop is called and the repository is downloaded as if nothing had been kept.
	Kept Kept
	Tip  string
	Drop func()
	// Keep, when set, is called with the commit's pack, a file in Scratch, for a next attempt.
	Keep func(sha, pack string)
}

// Kept is a repository's kept pack: it was downloaded for commit SHA.
type Kept struct {
	SHA  string
	Pack *os.File
	Size int64
}

// Exported is what Export wrote.
type Exported struct {
	SHA     string
	LeftOut int
}

// Exporter is implemented by a Git that can copy a repository's files for reading.
type Exporter interface {
	Export(ctx context.Context, r ExportRequest) (Exported, error)
	// Tip asks the remote which commit base is at, with the token of this attempt.
	Tip(ctx context.Context, repository, base string, tok Token) (string, error)
}

// ReadCache is where downloads are kept for the next attempt (adapters/fsstore), apart for every project and repository.
type ReadCache interface {
	// OpenPack opens what is kept for the repository and marks it as used; an error when there is nothing.
	OpenPack(project, repository string) (Kept, error)
	// KeepPack moves file in, in place of what was kept for the repository.
	KeepPack(project, repository, sha, file string) error
	// ForgetPacks deletes what is kept for the repository, or for all of the project ("").
	ForgetPacks(project, repository string) error
	KeptPacks() ([]domain.KeptPack, error)
	// RemovePack takes p out of the cache, unless it was kept or used since it was listed.
	RemovePack(p domain.KeptPack) error
	// EmptyTrash frees the space of what was taken out of the cache; the other methods never wait for that.
	EmptyTrash() error
}

// ReadStore is where the copies live (adapters/fsstore).
type ReadStore interface {
	// ReadsPath is the attempt's directory of copies, <owner>/<name> below it.
	ReadsPath(step string, fence int64) (string, error)
	// RemoveReads deletes it, whatever its permissions, without following links.
	RemoveReads(step string, fence int64) error
	// SealReads takes the write permission off the directories above the copies.
	SealReads(step string, fence int64) error
	// SweepReads deletes the copies of attempts without a workspace record.
	SweepReads() error
}

// ReadsRequest are the repositories an attempt may read. Own is its own one, which is never copied. Project and Epoch
// (ReadsEpoch when the assignment arrived) say what may be kept for the next attempt; without a project nothing is.
type ReadsRequest struct {
	Step    string
	Fence   int64
	Project string
	Epoch   uint64
	Own     string
	Reads   []Read
}

// PrepareReads copies r.Reads for the attempt, whose workspace is prepared already (Finish removes the copies). dir is the
// directory that holds them, "" when there is none.
func (m *Manager) PrepareReads(ctx context.Context, r ReadsRequest) (dir string, out []ReadCopy) {
	step, fence, rs := r.Step, r.Fence, r.Reads
	seen := map[string]bool{strings.ToLower(r.Own): true}
	for _, r := range rs {
		if k := strings.ToLower(r.Repository); !seen[k] {
			seen[k] = true
			out = append(out, ReadCopy{Repository: r.Repository, Branch: r.Base, Missing: r.Missing})
		}
	}
	for _, c := range out {
		if c.Missing != "" { // the Control Plane gives no access to it (any more)
			m.dropPack(r.Project, c.Repository)
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	fail := func(err error) (string, []ReadCopy) {
		for i := range out {
			if out[i].Missing == "" {
				out[i].Err = err
			}
		}
		return "", out
	}
	st, okStore := m.Store.(ReadStore)
	ex, okGit := m.Git.(Exporter)
	if !okStore || !okGit {
		return fail(ErrNotExported)
	}
	root, err := st.ReadsPath(step, fence)
	if err == nil && !domain.PlainDir(root) {
		err = errBadReadsDir
	}
	if err == nil {
		err = st.RemoveReads(step, fence) // left by a crash
	}
	if err != nil {
		return fail(err)
	}
	timeout := m.ReadsTimeout
	if timeout <= 0 {
		timeout = DefaultReadsTimeout
	}
	queued := true // the caller reports the phase
	release, err := acquire(ctx, m.slotSem(), Request{}, &queued)
	if err != nil {
		return fail(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, timeout) // waiting for the slot does not count
	defer cancel()
	tokens := map[string]Token{}
	for _, r := range rs {
		if k := strings.ToLower(r.Repository); tokens[k].Empty() {
			tokens[k] = r.Token
		}
	}
	m.trimPacks(0)
	budget := &readBudget{free: m.Store.Free, minFree: m.MinFree, room: m.trimPacks}
	sem, asking := make(chan struct{}, readsAtOnce), make(chan struct{}, tipsAtOnce)
	var wg sync.WaitGroup
	for i := range out {
		if out[i].Missing != "" {
			continue
		}
		wg.Go(func() {
			x := ExportRequest{Repository: out[i].Repository, Base: out[i].Branch, Token: tokens[strings.ToLower(out[i].Repository)],
				Scratch: filepath.Join(root, ".scratch-"+strconv.Itoa(i)), Check: budget.downloaded, Reserve: budget.reserve,
				Memory: m.ReadsMemory}
			asking <- struct{}{}
			err := m.useKept(ctx, ex, r.Project, r.Epoch, &x)
			<-asking
			if err != nil {
				out[i].Err = withCause(ctx, err)
				return
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			m.copyOne(ctx, ex, root, x, budget, &out[i])
		})
	}
	wg.Wait()
	m.trimPacks(0) // with what was kept now
	for _, c := range out {
		if c.Dir != "" {
			dir = root
		}
	}
	if dir != "" {
		err = st.SealReads(step, fence)
	}
	if dir == "" || err != nil {
		_ = st.RemoveReads(step, fence)
		if err != nil {
			for i := range out {
				out[i].Dir = ""
			}
			return fail(err)
		}
	}
	return dir, out
}

// withCause says that the attempt's time was up or it was cancelled, when that is why err happened.
func withCause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ctx.Err(), err)
	}
	return err
}

func checkRead(repository, base string) error {
	if err := domain.ValidRepository(repository); err != nil {
		return err
	}
	return domain.CheckBase(base)
}

func (m *Manager) copyOne(ctx context.Context, ex Exporter, root string, x ExportRequest, b *readBudget, c *ReadCopy) {
	owner, name, err := domain.SplitRepository(x.Repository)
	if err == nil {
		err = domain.CheckBase(x.Base)
	}
	if err == nil {
		err = b.space(0)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if x.Kept.Pack != nil {
			_ = x.Kept.Pack.Close()
		}
		c.Err = err
		return
	}
	x.Dir = filepath.Join(root, owner, name)
	e, err := ex.Export(ctx, x)
	if err != nil {
		c.Err = withCause(ctx, err)
		return
	}
	c.Dir, c.SHA, c.LeftOut = x.Dir, e.SHA, e.LeftOut
}

// readBudget keeps the copies of one attempt within the limits.
type readBudget struct {
	free    func() (uint64, error)
	minFree uint64
	room    func(need uint64) // gives way when there is not enough

	mu    sync.Mutex
	used  int64
	files int
}

// space reports whether need more bytes leave the free space a workspace needs.
func (b *readBudget) space(need int64) error {
	want := uint64(max(need, 0)) //nolint:gosec // G115: not negative
	free, err := b.free()
	if err == nil && free < b.minFree+want {
		b.room(want)
		free, err = b.free()
	}
	if err != nil {
		return fmt.Errorf("measuring free disk space: %w", err)
	}
	if free < b.minFree+want {
		return domain.ErrReadNoSpace
	}
	return nil
}

func (b *readBudget) downloaded(n int64) error {
	if n > domain.MaxReadBytes {
		return domain.ErrReadTooLarge
	}
	return b.space(0)
}

func (b *readBudget) reserve(n int64, files int) error {
	if err := b.space(n); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.used+n > domain.MaxReadTotalBytes || b.files+files > domain.MaxReadTotalFiles {
		return fmt.Errorf("%w: the repositories together take more than %d MiB or %d files", domain.ErrReadTooLarge,
			domain.MaxReadTotalBytes>>20, domain.MaxReadTotalFiles)
	}
	b.used, b.files = b.used+n, b.files+files
	return nil
}

// removeReads deletes the attempt's copies; what cannot be deleted is left to the sweep of the next start.
func (m *Manager) removeReads(step string, fence int64) {
	if st, ok := m.Store.(ReadStore); ok {
		if err := st.RemoveReads(step, fence); err != nil {
			m.logger().Warn("removing the copies of other repositories", "step", step, "fence", fence, "err", err)
		}
	}
}

// SweepReads deletes copies a crash left behind; call it before any attempt is prepared.
func (m *Manager) SweepReads() {
	if st, ok := m.Store.(ReadStore); ok {
		if err := st.SweepReads(); err != nil {
			m.logger().Warn("removing old copies of other repositories", "err", err)
		}
	}
}

func (m *Manager) logger() *slog.Logger {
	if m.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return m.Logger
}
