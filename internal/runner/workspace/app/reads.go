package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
}

// Exported is what Export wrote.
type Exported struct {
	SHA     string
	LeftOut int
}

// Exporter is implemented by a Git that can copy a repository's files for reading.
type Exporter interface {
	Export(ctx context.Context, r ExportRequest) (Exported, error)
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

// PrepareReads copies rs for the attempt, whose workspace is prepared already (Finish removes the copies). dir is the
// directory that holds them, "" when there is none. own is the attempt's own repository, which is never copied.
func (m *Manager) PrepareReads(ctx context.Context, step string, fence int64, own string, rs []Read) (dir string, out []ReadCopy) {
	seen := map[string]bool{strings.ToLower(own): true}
	for _, r := range rs {
		if k := strings.ToLower(r.Repository); !seen[k] {
			seen[k] = true
			out = append(out, ReadCopy{Repository: r.Repository, Branch: r.Base, Missing: r.Missing})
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
	budget := &readBudget{free: m.Store.Free, minFree: m.MinFree}
	sem := make(chan struct{}, readsAtOnce)
	var wg sync.WaitGroup
	for i := range out {
		if out[i].Missing != "" {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			m.copyOne(ctx, ex, root, filepath.Join(root, ".scratch-"+strconv.Itoa(i)), tokens[strings.ToLower(out[i].Repository)], budget, &out[i])
		})
	}
	wg.Wait()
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

func (m *Manager) copyOne(ctx context.Context, ex Exporter, root, scratch string, tok Token, b *readBudget, c *ReadCopy) {
	owner, name, err := domain.SplitRepository(c.Repository)
	if err == nil {
		err = domain.CheckBase(c.Branch)
	}
	if err == nil {
		err = b.space(0)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		c.Err = err
		return
	}
	dir := filepath.Join(root, owner, name)
	e, err := ex.Export(ctx, ExportRequest{Repository: c.Repository, Base: c.Branch, Token: tok, Scratch: scratch, Dir: dir,
		Check: b.downloaded, Reserve: b.reserve})
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		c.Err = err
		return
	}
	c.Dir, c.SHA, c.LeftOut = dir, e.SHA, e.LeftOut
}

// readBudget keeps the copies of one attempt within the limits.
type readBudget struct {
	free    func() (uint64, error)
	minFree uint64

	mu    sync.Mutex
	used  int64
	files int
}

// space reports whether need more bytes leave the free space a workspace needs.
func (b *readBudget) space(need int64) error {
	free, err := b.free()
	if err != nil {
		return fmt.Errorf("measuring free disk space: %w", err)
	}
	if free < b.minFree+uint64(max(need, 0)) { //nolint:gosec // G115: not negative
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
