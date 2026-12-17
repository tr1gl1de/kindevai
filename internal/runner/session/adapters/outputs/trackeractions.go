//go:build unix

package outputs

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// trackerAbsent: the outbox has no tracker actions file.
const trackerAbsent = "absent"

// collectTrackerActions copies the outbox's tracker actions file (KIN-478) into the collected directory as
// domain.CollectedTrackerActions: only a regular file with a single link and at most domain.MaxTrackerActionsBytes,
// reached from the outbox's descriptor without following a link. It returns why the file is skipped ("" copied,
// trackerAbsent none).
func collectTrackerActions(root, out *os.File) string {
	st, err := lstatAt(root, domain.TrackerActionsFile)
	switch {
	case errors.Is(err, unix.ENOENT):
		return trackerAbsent
	case err != nil:
		return domain.SkipUnreadable
	}
	if why := trackerFileProblem(st); why != "" {
		return why
	}
	_, why := copyFile(root, domain.TrackerActionsFile, st, out, domain.CollectedTrackerActions, domain.MaxTrackerActionsBytes)
	return why
}

// trackerFileProblem says why the entry seen as st is not a readable tracker actions file ("" it is).
func trackerFileProblem(st unix.Stat_t) string {
	switch {
	case mode(st) == unix.S_IFLNK:
		return domain.SkipSymlink
	case mode(st) != unix.S_IFREG:
		return domain.SkipSpecial
	case st.Nlink != 1:
		return domain.SkipHardlink
	case st.Size > domain.MaxTrackerActionsBytes:
		return domain.SkipTooLarge
	case st.Size == 0:
		return domain.SkipEmpty
	}
	return ""
}

// ReadTrackerActions reads the tracker actions file agent-exec collected into dir (KIN-478): nil and "" when there is
// none, nil and the reason when it cannot be read safely. The directory is untrusted (the agent could write there):
// neither it nor the file is reached through a link, and the file must be regular, single-linked and within the bound.
func ReadTrackerActions(dir string) ([]byte, string) {
	d, err := openDir(dir)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, ""
	case errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR):
		return nil, domain.SkipSymlink
	case err != nil:
		return nil, domain.SkipUnreadable
	}
	defer func() { _ = d.Close() }()
	st, err := lstatAt(d, domain.CollectedTrackerActions)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, ""
	case err != nil:
		return nil, domain.SkipUnreadable
	}
	if why := trackerFileProblem(st); why != "" {
		return nil, why
	}
	f, err := openAt(d, domain.CollectedTrackerActions, st)
	if err != nil {
		return nil, domain.SkipChanged
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, st.Size+1))
	if err != nil {
		return nil, domain.SkipUnreadable
	}
	if int64(len(b)) != st.Size {
		return nil, domain.SkipChanged
	}
	return b, ""
}

// TrackerActions reads the collected tracker actions file of dir (the session executor's outputs port).
func (r *Returner) TrackerActions(dir string) ([]byte, string) { return ReadTrackerActions(dir) }
