package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// KIN-613: a new App or key never replaces a GitHub App that may work before GitHub accepted it, nor takes repositories
// away without the Owner's word. It waits beside the App in use as a candidate.

// Vault slots of the credentials that wait with the candidate.
const (
	SecretGitHubCandidateKey           SecretName = "github.app_private_key_candidate" //nolint:gosec // G101: a vault slot name, not a credential
	SecretGitHubCandidateWebhookSecret SecretName = "github.webhook_secret_candidate"  //nolint:gosec // G101: a vault slot name, not a credential
)

// CandidateWait is how long an accepted App waits for the Owner when repositories would lose access: enough to have an
// organisation approve the installation. Its credentials are deleted then.
const CandidateWait = 24 * time.Hour

// CandidateRecheck is how often the platform itself tests a waiting App again, so that it takes over once nothing would be
// lost even when nobody looks.
const CandidateRecheck = time.Hour

// ErrCandidateChanged: the App the Owner agreed to use is not waiting any more, or it would take away more than they saw.
var ErrCandidateChanged = errors.New("the new github app changed since it was shown")

// AccessLoss is what a repository loses with another App.
type AccessLoss string

const (
	LossNone         AccessLoss = ""
	LossNotInstalled AccessLoss = "not_installed"
	LossSuspended    AccessLoss = "suspended"
	LossPermission   AccessLoss = "permission_missing" // see Missing
	LossRunners      AccessLoss = "runners"            // only its GitHub Actions runners: no Administration
	LossUnchecked    AccessLoss = "unchecked"          // GitHub did not say, for this App or the one in use, or it was added after the test
)

// RepositoryAccess is what the test of a candidate found out about one repository ("owner/name").
type RepositoryAccess struct {
	FullName     string            `json:"fullName"`
	Installation InstallationState `json:"installation"` // ID 0: not installed there
	Unknown      bool              `json:"unknown,omitempty"`
}

// GitHubCandidate is a new App, or a new key of the App in use, that is being tested, waits for the Owner or was refused.
type GitHubCandidate struct {
	App GitHubApp
	// AcceptedAt: GitHub accepted it, but repositories would lose access; it waits until AcceptedAt+CandidateWait.
	AcceptedAt *time.Time
	// ClearWebhook: the App has no webhook, so the secret of the replaced one goes with it.
	ClearWebhook bool
	Access       []RepositoryAccess
	// Consent is the Owner's word to use a waiting App although repositories lose access.
	Consent *Consent
}

// AcceptedLoss is a loss the Owner was shown and agreed to.
type AcceptedLoss struct {
	FullName string     `json:"fullName"`
	Reason   AccessLoss `json:"reason"`
	Missing  []string   `json:"missing,omitempty"`
}

// Consent holds for one test: the App takes over if that finds no loss but the accepted ones. Otherwise it is Outdated and
// stays only to tell what changed.
type Consent struct {
	By       string         `json:"by"`
	Losses   []AcceptedLoss `json:"losses"`
	Outdated bool           `json:"outdated,omitempty"`
}

// Covers reports whether the Owner agreed to this loss, or to a greater one of the same repository.
func (c Consent) Covers(fullName string, why AccessLoss, missing []string) bool {
	return slices.ContainsFunc(c.Losses, func(a AcceptedLoss) bool {
		if !strings.EqualFold(a.FullName, fullName) {
			return false
		}
		switch a.Reason {
		case LossNotInstalled, LossSuspended: // everything
			return true
		case LossPermission:
			if why == LossRunners {
				missing = []string{AdministrationPermission}
			} else if why != LossPermission {
				return false
			}
			return !slices.ContainsFunc(missing, func(p string) bool { return !slices.Contains(a.Missing, p) })
		}
		return a.Reason == why
	})
}

// Switching reports that the App is tested to take over with the Owner's consent.
func (c GitHubCandidate) Switching() bool {
	return c.Consent != nil && !c.Consent.Outdated && c.App.Check.Status == CheckPending
}

// Outdated reports that the last consent did not cover what the test found.
func (c GitHubCandidate) Outdated() bool { return c.Consent != nil && c.Consent.Outdated }

// failed withdraws a consent whose test gave no answer: the Owner is asked again.
func (c *GitHubCandidate) failed() {
	if !c.Outdated() {
		c.Consent = nil
	}
}

// RecheckDue reports a waiting App whose last test is CandidateRecheck old; not when another one could outlast the wait.
func (c GitHubCandidate) RecheckDue(now time.Time) bool {
	if c.At(now).State() != CandidateWaiting || !now.Add(CheckTimeout).Before(c.AcceptedAt.Add(CandidateWait)) {
		return false
	}
	k := c.App.Check
	due := func(at *time.Time) bool { return at == nil || !now.Before(at.Add(CandidateRecheck)) }
	return due(k.RequestedAt) && due(k.CheckedAt)
}

// CandidateState is what the Owner sees.
type CandidateState string

const (
	CandidateTesting CandidateState = "testing"
	CandidateWaiting CandidateState = "waiting"
	CandidateRefused CandidateState = "refused"
)

// At is the candidate as it stands at now: an overdue test has failed, an overdue wait is over.
func (c GitHubCandidate) At(now time.Time) GitHubCandidate {
	if was := c.App.Check.Status; was != c.App.Check.At(now).Status {
		c.App.Check = c.App.Check.At(now)
		c.failed()
	}
	if c.AcceptedAt != nil && c.App.Check.Status != CheckPending && !now.Before(c.AcceptedAt.Add(CandidateWait)) {
		c.AcceptedAt = nil
		c.App.Check.Status, c.App.Check.Code, c.App.Check.Detail = CheckFailed, "expired", ""
	}
	return c
}

// Overdue reports that At changes the candidate: its result is to be stored and, once refused, its secrets deleted.
func (c GitHubCandidate) Overdue(now time.Time) bool {
	return c.App.Check.Status != c.At(now).App.Check.Status || (c.AcceptedAt != nil) != (c.At(now).AcceptedAt != nil)
}

// State at the time of At.
func (c GitHubCandidate) State() CandidateState {
	switch {
	case c.App.Check.Status == CheckPending:
		return CandidateTesting
	case c.AcceptedAt != nil:
		return CandidateWaiting
	}
	return CandidateRefused
}

// Finish records the result of test id; false for a superseded or finished one. A waiting App that GitHub accepted before
// goes on waiting through an outage; everything else that is not OK refuses the candidate. An answer after the time limit
// is a timeout.
func (c *GitHubCandidate) Finish(id string, r CheckResult, now time.Time) bool {
	if !c.App.Check.FinishInTime(id, r, now) {
		return false
	}
	if c.App.Check.Status == CheckFailed {
		c.failed()
		if blamesSettings(c.App.Check.Code) {
			c.AcceptedAt = nil
		}
	}
	return true
}

// Wait keeps an accepted App for the Owner; the time runs from the first acceptance.
func (c *GitHubCandidate) Wait(now time.Time) {
	if c.AcceptedAt == nil {
		c.AcceptedAt = &now
	}
}

// access finds what is known of a repository.
func (c GitHubCandidate) access(fullName string) (RepositoryAccess, bool) {
	for _, a := range c.Access {
		if strings.EqualFold(a.FullName, fullName) {
			return a, true
		}
	}
	return RepositoryAccess{}, false
}

// InstallationOn is the candidate's installation on a repository, 0 when it has none or it is not known.
func (c GitHubCandidate) InstallationOn(fullName string) int64 {
	a, _ := c.access(fullName)
	return a.Installation.ID
}

// AppUse is a repository the App in use works in: agents push and merge there, or GitHub Actions runners serve it.
type AppUse struct {
	FullName       string
	InstallationID int64 // 0: not known whether the App in use reaches it
	Agents         bool
	Runners        bool
}

// Loss says what a repository the App in use reaches loses with the candidate, and which permissions are missing. What the
// App in use lacks as well is not lost; while it is not known what that App reaches, a loss is LossUnchecked. The same App
// with another key loses nothing.
func (c GitHubCandidate) Loss(current GitHubApp, u AppUse) (AccessLoss, []string) {
	why, missing := c.loss(current, u)
	if why != LossNone && u.InstallationID == 0 {
		return LossUnchecked, nil
	}
	return why, missing
}

func (c GitHubCandidate) loss(current GitHubApp, u AppUse) (AccessLoss, []string) {
	if c.App.AppID == current.AppID {
		return LossNone, nil
	}
	a, ok := c.access(u.FullName)
	switch {
	case !ok || a.Unknown:
		return LossUnchecked, nil
	case a.Installation.ID == 0:
		return LossNotInstalled, nil
	}
	var old InstallationState
	if i := slices.IndexFunc(current.Installations, func(i InstallationState) bool { return i.ID == u.InstallationID }); i >= 0 {
		old = current.Installations[i]
	}
	if a.Installation.Suspended && !old.Suspended {
		return LossSuspended, nil
	}
	if u.Agents {
		var missing []string
		for _, p := range a.Installation.Missing {
			if !slices.Contains(old.Missing, p) {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			if u.Runners && !a.Installation.Runners { // the runners go, too: the Owner is to know
				missing = append(missing, AdministrationPermission)
			}
			return LossPermission, missing
		}
	}
	if u.Runners && !a.Installation.Runners {
		return LossRunners, nil
	}
	return LossNone, nil
}

// MayWork reports whether the App can be in use: everything but a test that blamed its id or key (see
// YouTrackConnection.MayWork).
func (a GitHubApp) MayWork() bool { return a.Check.mayWork() }
