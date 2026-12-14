package domain

import (
	"errors"
	"time"
)

// ErrReadAccessOff: the project does not let its agents read its other repositories (KIN-329).
var ErrReadAccessOff = errors.New("reading the project's other repositories is off")

// ReadAccess is whether agents working on one repository of a project may read the project's others (KIN-329). The zero
// value is off; only the Owner changes it.
type ReadAccess struct {
	Enabled bool
	ByID    string
	By      string // login; "" when it was never set
	At      time.Time
}
