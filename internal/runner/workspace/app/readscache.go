package app

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Keeping what was downloaded of other repositories (KIN-345), so that the next attempt of the project downloads only what
// changed. Access is never decided by what is kept: a repository is copied only when the Control Plane sent its credential
// with this assignment, and only at the commit the remote names for that credential now.

// ReadsEpoch is to be taken when an assignment arrives. ForgetReads changes it, so what an attempt from before still
// downloads is not kept afterwards.
func (m *Manager) ReadsEpoch(project string) uint64 {
	m.packs.Lock()
	defer m.packs.Unlock()
	return m.epochs[project]
}

// ForgetReads deletes what is kept for the project's repository, or for all of them (""): the Owner took the access away.
func (m *Manager) ForgetReads(project, repository string) {
	c, ok := m.Store.(ReadCache)
	if !ok {
		return
	}
	m.packs.Lock()
	if m.epochs == nil {
		m.epochs = map[string]uint64{}
	}
	m.epochs[project]++
	err := c.ForgetPacks(project, repository)
	m.packs.Unlock()
	if err != nil {
		m.logger().Warn("deleting what was kept of other repositories", "project", project, "repository", repository, "err", err)
	}
	// The runner's other commands do not wait; what a crash leaves goes when TrimReads starts. Who waits already will see
	// what was just taken out.
	if !m.trashAsked.Swap(true) {
		go func() {
			m.trashing.Lock()
			defer m.trashing.Unlock()
			m.trashAsked.Store(false) // before the trash is read: what comes from now on needs another run
			m.emptyTrashLocked(c)
		}()
	}
}

// emptyTrash runs one at a time.
func (m *Manager) emptyTrash(c ReadCache) {
	m.trashing.Lock()
	defer m.trashing.Unlock()
	m.emptyTrashLocked(c)
}

func (m *Manager) emptyTrashLocked(c ReadCache) {
	if err := c.EmptyTrash(); err != nil {
		m.logger().Warn("freeing the space of what was kept of other repositories", "err", err)
	}
}

// useKept completes x with what is kept for the repository. An error means that the remote does not confirm it: then there is
// no copy, and what was kept is deleted.
func (m *Manager) useKept(ctx context.Context, ex Exporter, project string, epoch uint64, x *ExportRequest) error {
	c, ok := m.Store.(ReadCache)
	if !ok || project == "" || checkRead(x.Repository, x.Base) != nil {
		return nil
	}
	repository := x.Repository
	x.Drop = func() { m.dropPack(project, repository) }
	x.Keep = func(sha, file string) {
		m.packs.Lock()
		defer m.packs.Unlock()
		if m.epochs[project] != epoch {
			return
		}
		if err := c.KeepPack(project, repository, sha, file); err != nil {
			m.logger().Warn("keeping a repository for the next attempt", "repository", repository, "err", err)
		}
	}
	m.packs.Lock()
	kept, err := c.OpenPack(project, repository)
	m.packs.Unlock()
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			x.Drop()
		}
		return nil
	}
	tip, err := ex.Tip(ctx, repository, x.Base, x.Token)
	if err != nil {
		_ = kept.Pack.Close()
		if ctx.Err() == nil {
			x.Drop()
		}
		return err
	}
	x.Kept, x.Tip = kept, tip
	return nil
}

func (m *Manager) dropPack(project, repository string) {
	c, ok := m.Store.(ReadCache)
	if !ok || project == "" || domain.ValidRepository(repository) != nil {
		return
	}
	m.packs.Lock()
	defer m.packs.Unlock()
	if err := c.ForgetPacks(project, repository); err != nil {
		m.logger().Warn("deleting what was kept of another repository", "repository", repository, "err", err)
	}
}

// TrimReadsEvery is how often the runner looks for packs that are too old, also when no attempt reads other repositories.
const TrimReadsEvery = time.Hour

// TrimReads deletes what is too old or too much, and what a crash left in the trash, at once and on every tick, until ctx
// ends.
func (m *Manager) TrimReads(ctx context.Context, tick <-chan time.Time) {
	m.trimPacks(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			m.trimPacks(0)
		}
	}
}

// trimPacks keeps the packs within their limits, and deletes more of them, the longest unused first, until need bytes and
// the free space a workspace needs are there.
func (m *Manager) trimPacks(need uint64) {
	c, ok := m.Store.(ReadCache)
	if !ok {
		return
	}
	defer m.emptyTrash(c) // also what Keep and Drop took out
	ps, err := c.KeptPacks()
	if err != nil {
		m.logger().Warn("listing what is kept of other repositories", "err", err)
		return
	}
	remove := func(p domain.KeptPack) {
		m.packs.Lock()
		err := c.RemovePack(p)
		m.packs.Unlock()
		if err != nil {
			m.logger().Warn("deleting what was kept of another repository", "path", p.Path, "err", err)
		}
	}
	expired, rest := domain.ExpiredPacks(ps, time.Now())
	for _, p := range expired {
		remove(p)
	}
	m.emptyTrash(c)
	for _, p := range rest {
		if free, err := m.Store.Free(); err != nil || free >= m.MinFree+need {
			return
		}
		remove(p)
	}
}
