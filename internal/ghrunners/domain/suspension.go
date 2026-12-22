package domain

import (
	"errors"
	"slices"
	"strings"
)

// ErrInstallationSuspended: the repository's account has suspended the GitHub App, so nothing can be registered there.
var ErrInstallationSuspended = errors.New("the repository's account has suspended the GitHub App")

// Suspension is an installation of the App that its account suspended (KIN-619): GitHub refuses it everything until the
// account lifts it, so it says nothing about its repositories.
type Suspension struct {
	InstallationID int64
	Account        string
}

// Suspensions are the installations currently suspended.
type Suspensions []Suspension

// Holds reports that r belongs to a suspended installation: by its installation, or by its owner, as an account has one
// installation and the stored one may be an earlier (reinstalled App) or not known yet.
func (s Suspensions) Holds(r Repository) bool {
	owner, _, _ := strings.Cut(r.FullName, "/")
	return slices.ContainsFunc(s, func(x Suspension) bool {
		return r.InstallationID == x.InstallationID || strings.EqualFold(owner, x.Account)
	})
}
