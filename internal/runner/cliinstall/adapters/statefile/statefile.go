// Package statefile keeps the state of the last CLI install (KIN-290) in the runner's data directory.
package statefile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
)

// File is the state file at Path.
type File struct{ Path string }

// Load returns the saved state; nil when there is none.
func (f File) Load() (*protocol.CLIInstallState, error) {
	b, err := secfile.ReadPrivate(f.Path, 4096)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s protocol.CLIInstallState
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f.Path, err)
	}
	if err := s.Validate(); err != nil { // never reported
		return nil, fmt.Errorf("%s: %w", f.Path, err)
	}
	return &s, nil
}

// Save replaces the saved state.
func (f File) Save(s protocol.CLIInstallState) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return secfile.WriteReplace(f.Path, b)
}
