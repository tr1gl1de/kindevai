// Package statefile keeps the workload manager's state (KIN-213) in an owner-only JSON file: every save writes a
// temp file, fsyncs it, renames it over the old one and fsyncs the directory, so a crash leaves either the old or the
// new state, never a mix. It holds no secret.
package statefile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
)

// maxBytes bounds the file: 16 runners' specs and the action records.
const maxBytes = 4 << 20

// File stores the state at Path (mode 0600 in a 0700 directory).
type File struct{ Path string }

var _ app.Store = File{}

// Load reads the state; ok=false when none was stored. A corrupt file is moved aside (<path>.corrupt) and the
// manager starts empty: the runners' Docker objects are then foreign to it and left alone until a desired state
// names them again.
func (f File) Load() (app.State, bool, error) {
	b, err := secfile.ReadPrivate(f.Path, maxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return app.State{}, false, nil
	}
	if err != nil {
		return app.State{}, false, fmt.Errorf("reading %s: %w", f.Path, err)
	}
	var st app.State
	if err := json.Unmarshal(b, &st); err != nil || st.Version > app.StateVersion {
		if rerr := os.Rename(f.Path, f.Path+".corrupt"); rerr != nil {
			return app.State{}, false, fmt.Errorf("%s is unreadable and cannot be moved aside: %w", f.Path, rerr)
		}
		return app.State{}, false, nil
	}
	return st, true, nil
}

// Save replaces the state durably.
func (f File) Save(st app.State) error {
	if err := secfile.EnsureDir(filepath.Dir(f.Path)); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return secfile.WriteReplace(f.Path, b)
}
