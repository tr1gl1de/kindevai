//go:build unix

package outputs

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// trackerAbsent: the outbox has no such file.
const trackerAbsent = "absent"

// agentFile is a file the agent writes at the top of its outbox for the runner, not for the user (KIN-478 tracker
// actions, KIN-480 decision request): its name in the outbox and in the collected directory, and its size bound.
type agentFile struct {
	name, collected string
	max             int64
}

var (
	trackerFile  = agentFile{domain.TrackerActionsFile, domain.CollectedTrackerActions, domain.MaxTrackerActionsBytes}
	decisionFile = agentFile{domain.DecisionRequestFile, domain.CollectedDecisionRequest, domain.MaxDecisionBytes}
	// agentFiles are looked up by name before the listing, so a crowded outbox cannot hide them.
	agentFiles = []agentFile{trackerFile, decisionFile}
)

// isAgentFile reports a name of agentFiles (collected apart, never an artifact).
func isAgentFile(name string) bool {
	for _, f := range agentFiles {
		if f.name == name {
			return true
		}
	}
	return false
}

// collectAgentFile copies the outbox's file f into the collected directory: only a regular file with a single link and
// at most f.max bytes, reached from the outbox's descriptor without following a link. It returns why the file is
// skipped ("" copied, trackerAbsent none).
func collectAgentFile(root, out *os.File, f agentFile) string {
	st, err := lstatAt(root, f.name)
	switch {
	case errors.Is(err, unix.ENOENT):
		return trackerAbsent
	case err != nil:
		return domain.SkipUnreadable
	}
	if why := agentFileProblem(st, f.max); why != "" {
		return why
	}
	_, why := copyFile(root, f.name, st, out, f.collected, f.max)
	return why
}

// agentFileProblem says why the entry seen as st is not a readable agent file of at most max bytes ("" it is).
func agentFileProblem(st unix.Stat_t, max int64) string {
	switch {
	case mode(st) == unix.S_IFLNK:
		return domain.SkipSymlink
	case mode(st) != unix.S_IFREG:
		return domain.SkipSpecial
	case st.Nlink != 1:
		return domain.SkipHardlink
	case st.Size > max:
		return domain.SkipTooLarge
	case st.Size == 0:
		return domain.SkipEmpty
	}
	return ""
}

// readAgentFile reads the file f agent-exec collected into dir: nil and "" when there is none, nil and the reason when
// it cannot be read safely. The directory is untrusted (the agent could write there): neither it nor the file is
// reached through a link, and the file must be regular, single-linked and within the bound.
func readAgentFile(dir string, f agentFile) ([]byte, string) {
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
	st, err := lstatAt(d, f.collected)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, ""
	case err != nil:
		return nil, domain.SkipUnreadable
	}
	if why := agentFileProblem(st, f.max); why != "" {
		return nil, why
	}
	fh, err := openAt(d, f.collected, st)
	if err != nil {
		return nil, domain.SkipChanged
	}
	defer func() { _ = fh.Close() }()
	b, err := io.ReadAll(io.LimitReader(fh, st.Size+1))
	if err != nil {
		return nil, domain.SkipUnreadable
	}
	if int64(len(b)) != st.Size {
		return nil, domain.SkipChanged
	}
	return b, ""
}

// ReadTrackerActions reads the tracker actions file agent-exec collected into dir (KIN-478; see readAgentFile).
func ReadTrackerActions(dir string) ([]byte, string) { return readAgentFile(dir, trackerFile) }

// ReadDecisionRequest reads the decision request agent-exec collected into dir (KIN-480; see readAgentFile).
func ReadDecisionRequest(dir string) ([]byte, string) { return readAgentFile(dir, decisionFile) }

// TrackerActions reads the collected tracker actions file of dir (the session executor's outputs port).
func (r *Returner) TrackerActions(dir string) ([]byte, string) { return ReadTrackerActions(dir) }

// DecisionRequest reads the collected decision request of dir (the session executor's outputs port).
func (r *Returner) DecisionRequest(dir string) ([]byte, string) { return ReadDecisionRequest(dir) }
