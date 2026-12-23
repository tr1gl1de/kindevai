package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// GitHub API for self-hosted runners (KIN-211, KIN-A-30 §5, KIN-A-31 §9): installation repositories, repository
// runners, registration/remove tokens and runner labels. Repositories are identified by their stable GitHub id; the
// name is only what GitHub calls the repository now (it changes on rename/transfer).

// Typed GitHub failures: every error of the GitHub adapter wraps one of these (errors.Is), so callers decide on
// retries and Owner-facing messages without parsing codes. Errors never carry credentials or response bodies.
var (
	// ErrGitHubUnauthorized: GitHub rejected the App credentials or the installation token (HTTP 401).
	ErrGitHubUnauthorized = errors.New("github: credentials rejected")
	// ErrGitHubForbidden: the call is not allowed for the App (HTTP 403 that is not a rate limit).
	ErrGitHubForbidden = errors.New("github: forbidden")
	// ErrGitHubPermissionMissing: the App lacks a permission the call needs; for runners the Owner must add the
	// Repository permission "Administration: Read and write" to the App and approve it on the installation.
	ErrGitHubPermissionMissing = errors.New("github: the app lacks a required permission")
	// ErrGitHubNotFound: the resource does not exist or the App lost access (a deleted repository, a removed runner).
	ErrGitHubNotFound = errors.New("github: not found")
	// ErrGitHubUnprocessable: GitHub refused the request as invalid (HTTP 422).
	ErrGitHubUnprocessable = errors.New("github: request refused")
	// ErrGitHubRateLimited: a primary or secondary rate limit; retry after the wait the error reports.
	ErrGitHubRateLimited = errors.New("github: rate limited")
	// ErrGitHubUnavailable: GitHub answered 5xx or could not be reached.
	ErrGitHubUnavailable = errors.New("github: unavailable")
	// ErrGitHubRepositoryRenamed: GitHub knows the repository under another owner or name (HTTP 301, 307 or 308 to
	// /repositories/{id}). Asking again under the old name never helps (KIN-362).
	ErrGitHubRepositoryRenamed = errors.New("github: the repository has another name now")
	// ErrGitHubAnswerTooLarge: GitHub answered, but with more than Kindevai reads of one answer (KIN-347). Asking again
	// does not help.
	ErrGitHubAnswerTooLarge = errors.New("github: answer too large for Kindevai")
	// ErrGitHubSuspended: the App's installation is suspended by its account; only a person lifts it (KIN-528).
	ErrGitHubSuspended = fmt.Errorf("installation suspended: %w", ErrGitHubForbidden)
	// ErrGitHubIPAllowList: the organisation's IP allow list does not let this server in (KIN-621).
	ErrGitHubIPAllowList = fmt.Errorf("ip allow list: %w", ErrGitHubForbidden)
)

// RunnerPermissionHint is the actionable message for ErrGitHubPermissionMissing on runner calls.
const RunnerPermissionHint = "the GitHub App needs the Repository permission \"Administration: Read and write\": " +
	"add it in the App settings and approve the new permission on each installation"

// Installation is one installation of the App (an account that installed it).
type Installation struct {
	ID          int64
	Account     string
	URL         string            // its settings page on GitHub
	Suspended   bool              // suspended by its account: no tokens are issued
	Permissions map[string]string // granted by the account, e.g. "contents": "write"
}

// InstalledRepository is a repository the App can access, keyed by its stable GitHub id.
type InstalledRepository struct {
	ID            int64
	Owner         string
	Name          string
	FullName      string
	Private       bool
	Archived      bool
	DefaultBranch string
}

// RunnerLabel is one label of a runner; read-only labels (self-hosted, OS, architecture) are set by GitHub.
type RunnerLabel struct {
	Name     string
	ReadOnly bool
}

// ActionsRunner is a self-hosted runner registered on a repository.
type ActionsRunner struct {
	ID     int64
	Name   string
	OS     string
	Status string // "online" or "offline"
	Busy   bool
	Labels []RunnerLabel
}

// CustomLabels are the runner's labels the platform may change.
func (r ActionsRunner) CustomLabels() []string {
	var out []string
	for _, l := range r.Labels {
		if !l.ReadOnly {
			out = append(out, l.Name)
		}
	}
	return out
}

// RunnerToken is a short-lived registration or remove token. It is requested just in time for one runner
// operation and never stored or logged.
type RunnerToken struct {
	Token     Secret
	ExpiresAt time.Time
}

// MaxRunnerLabels is GitHub's limit of custom labels per call.
const MaxRunnerLabels = 100

// ValidateRunnerLabels checks a custom label set before it is sent: 1..100 labels, each 1..100 printable characters
// without whitespace, commas or slashes, and not "." or ".." (either would change the request path of a
// single-label delete).
func ValidateRunnerLabels(labels []string) error {
	if len(labels) == 0 || len(labels) > MaxRunnerLabels {
		return invalid("labels", "labels_count")
	}
	for _, l := range labels {
		if err := ValidateRunnerLabel(l); err != nil {
			return err
		}
	}
	return nil
}

// ValidateRunnerLabel checks one custom label (see ValidateRunnerLabels).
func ValidateRunnerLabel(l string) error {
	if l == "" || l == "." || l == ".." || len(l) > 100 || strings.ContainsAny(l, ",/") {
		return invalid("labels", "label_format")
	}
	for _, r := range l {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return invalid("labels", "label_format")
		}
	}
	return nil
}
