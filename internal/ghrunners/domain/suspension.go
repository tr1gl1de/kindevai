package domain

import (
	"errors"
	"slices"
	"strings"
)

var (
	// ErrInstallationSuspended: the repository's account has suspended the GitHub App, so nothing can be registered there.
	ErrInstallationSuspended = errors.New("the repository's account has suspended the GitHub App")
	// ErrInstallationRefused: GitHub refuses the App the repository's installation for another lasting reason (KIN-621).
	ErrInstallationRefused = errors.New("GitHub refuses the App access to the repository's account")
)

// Why GitHub refuses an installation that is not suspended.
const (
	RefusalIPAllowList = "ip_allow_list"      // the organisation's IP allow list leaves this server out
	RefusalPermission  = "permission_missing" // the account has not accepted the App's permissions
	RefusalForbidden   = "forbidden"          // anything else GitHub answers with a 403, such as a blocked account
)

// Suspension is an installation of the App that GitHub gives nothing of: its account suspended it (KIN-619), or GitHub
// refuses it for the reason Refusal (KIN-621). It says nothing about the installation's repositories.
type Suspension struct {
	InstallationID int64
	Account        string
	Refusal        string // "": suspended
}

// Reason is why the installation gives nothing: "suspended" or the refusal.
func (x Suspension) Reason() string {
	if x.Refusal == "" {
		return "suspended"
	}
	return x.Refusal
}

// Err is why nothing can be done with the installation's repositories.
func (x Suspension) Err() error {
	if x.Refusal == "" {
		return ErrInstallationSuspended
	}
	return &RefusedError{Refusal: x.Refusal}
}

// RefusedError is ErrInstallationRefused with its reason.
type RefusedError struct{ Refusal string }

func (e *RefusedError) Error() string { return ErrInstallationRefused.Error() + ": " + e.Refusal }

func (e *RefusedError) Unwrap() error { return ErrInstallationRefused }

// Suspensions are the installations GitHub currently gives nothing of.
type Suspensions []Suspension

// Find returns the installation that holds r: by its installation, or by its owner, as an account has one
// installation and the stored one may be an earlier (reinstalled App) or not known yet.
func (s Suspensions) Find(r Repository) (Suspension, bool) {
	owner, _, _ := strings.Cut(r.FullName, "/")
	i := slices.IndexFunc(s, func(x Suspension) bool {
		return r.InstallationID == x.InstallationID || strings.EqualFold(owner, x.Account)
	})
	if i < 0 {
		return Suspension{}, false
	}
	return s[i], true
}

// Holds reports that r belongs to one of them.
func (s Suspensions) Holds(r Repository) bool {
	_, held := s.Find(r)
	return held
}
