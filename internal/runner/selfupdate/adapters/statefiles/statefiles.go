// Package statefiles stores the self-update's shared files (KIN-232): the daemon's request and status in its data
// directory, the updater's result and pending marker (KIN-259) in the update unit's state directory. Reads never follow a symlink and are
// bounded; writes are atomic (temp file + rename in the same directory).
package statefiles

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// Files are the self-update files of one installation. DataDir is the daemon's data directory (owned by the
// runner's user), StateDir the update unit's state directory (root's for a system install). The updater never
// writes into DataDir: running as root there could be turned against root through a planted link.
type Files struct {
	DataDir, StateDir string
	// OldStateDir is read when StateDir has no such file (KIN-344): systemd before 254 keeps a user unit's state below
	// ~/.config. Nothing is written there by this name: the updater gets the unit's real directory as its StateDir.
	OldStateDir string
}

// ErrNotRegular: a state file is a symlink or not a regular file.
var ErrNotRegular = errors.New("not a regular file")

// readFile reads a regular file without following a symlink, at most domain.MaxStateFile bytes. ok=false: it does not exist.
func readFile(path string) (b []byte, ok bool, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: fixed name in a configured dir
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if errors.Is(err, syscall.ELOOP) {
		return nil, false, fmt.Errorf("%s: %w (a symlink)", path, ErrNotRegular)
	}
	if err != nil {
		return nil, false, fmt.Errorf("opening %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("checking %s: %w", path, err)
	}
	if !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s: %w", path, ErrNotRegular)
	}
	b, err = io.ReadAll(io.LimitReader(f, domain.MaxStateFile+1))
	if err != nil {
		return nil, false, fmt.Errorf("reading %s: %w", path, err)
	}
	if len(b) > domain.MaxStateFile {
		return nil, false, fmt.Errorf("%s: %w: larger than %d bytes", path, domain.ErrStateFile, domain.MaxStateFile)
	}
	return b, true, nil
}

// Request reads the daemon's update request (fs.ErrNotExist when there is none).
func (f Files) Request() (protocol.AgentUpdate, error) {
	b, ok, err := readFile(filepath.Join(f.DataDir, domain.RequestFile))
	if err == nil && !ok {
		err = fmt.Errorf("no update request in %s: %w", f.DataDir, fs.ErrNotExist)
	}
	if err != nil {
		return protocol.AgentUpdate{}, err
	}
	return domain.ParseRequest(b)
}

// SaveRequest writes the update request (mode 0600; the daemon runs as the data dir's owner).
func (f Files) SaveRequest(r protocol.AgentUpdate) error {
	b, err := domain.EncodeRequest(r)
	if err != nil {
		return err
	}
	return secfile.WriteReplace(filepath.Join(f.DataDir, domain.RequestFile), b)
}

// Status reads the daemon's status (fs.ErrNotExist when it never wrote one).
func (f Files) Status() (domain.AgentStatus, error) {
	b, ok, err := readFile(filepath.Join(f.DataDir, domain.StatusFile))
	if err == nil && !ok {
		err = fs.ErrNotExist
	}
	if err != nil {
		return domain.AgentStatus{}, err
	}
	return domain.ParseStatus(b)
}

// WriteStatus writes the daemon's status (mode 0600).
func (f Files) WriteStatus(s domain.AgentStatus) error {
	b, err := domain.EncodeStatus(s)
	if err != nil {
		return err
	}
	return secfile.WriteReplace(filepath.Join(f.DataDir, domain.StatusFile), b)
}

// Result reads the last self-update result; nil when there is none.
func (f Files) Result() (*protocol.AgentUpdateResult, error) { return f.readResult(domain.ResultFile) }

// SaveResult writes the result atomically with mode 0644: the daemon (another user for a system install) reads it.
func (f Files) SaveResult(r protocol.AgentUpdateResult) error {
	return f.writeResult(domain.ResultFile, r)
}

// Pending reads the marker of an update whose new agent is not confirmed yet (KIN-259); nil when there is none.
func (f Files) Pending() (*protocol.AgentUpdateResult, error) {
	return f.readResult(domain.PendingFile)
}

// SavePending writes the marker (mode 0644: the daemon checks for it when it starts).
func (f Files) SavePending(r protocol.AgentUpdateResult) error {
	return f.writeResult(domain.PendingFile, r)
}

// ClearPending removes the marker (none: nothing to do).
func (f Files) ClearPending() error {
	err := os.Remove(filepath.Join(f.StateDir, domain.PendingFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (f Files) readResult(name string) (*protocol.AgentUpdateResult, error) {
	if f.StateDir == "" {
		return nil, nil
	}
	b, ok, err := readFile(filepath.Join(f.StateDir, name))
	if err == nil && !ok && f.OldStateDir != "" {
		b, ok, err = readFile(filepath.Join(f.OldStateDir, name))
	}
	if err != nil || !ok {
		return nil, err
	}
	r, err := domain.ParseResult(b)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (f Files) writeResult(name string, r protocol.AgentUpdateResult) error {
	b, err := domain.EncodeResult(r)
	if err != nil {
		return err
	}
	path := filepath.Join(f.StateDir, name)
	tmp, err := os.CreateTemp(f.StateDir, name+".tmp*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	name = tmp.Name()
	_, werr := tmp.Write(b)
	cherr := tmp.Chmod(0o644) //nolint:gosec // G302: the daemon's user reads the result; it holds no secret
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, cherr, serr, cerr); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
