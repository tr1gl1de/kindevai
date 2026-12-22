package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// CI on a pull request's head and its merge (KIN-37, KB KIN-A-20): the CI status of a commit combines all its
// latest check runs; a pull request is merged (merge commit) only while its head is the expected commit and its
// base is the repository's integration branch, never main/master.

var (
	// ErrHeadMoved: the pull request's head is not the commit that was checked (GitHub 409, or a later push).
	ErrHeadMoved = errors.New("the pull request's head moved")
	// ErrNotMergeable: GitHub refuses the merge (conflicts, branch protection, closed pull request).
	ErrNotMergeable = errors.New("the pull request cannot be merged")
)

// CI states of a commit.
const (
	CIStatePending = "pending"
	CIStatePassed  = "passed"
	CIStateFailed  = "failed"
	// CIStateNone: the commit has no check run at all (a repository without CI, KIN-105); still not green.
	CIStateNone = "none"
)

// CommitStatus is a commit's combined status (the legacy Statuses API, KIN-436): State success | pending | failure |
// error, Total how many statuses there are (0: none, whatever State says).
type CommitStatus struct {
	State string
	Total int
}

// CombineStatus is the CI state of a head that has no check runs: its commit statuses, or CIStateNone without any.
func CombineStatus(s CommitStatus) (state, detail string) {
	switch {
	case s.Total == 0:
		return CIStateNone, ""
	case s.State == "success":
		return CIStatePassed, ""
	case s.State == "failure" || s.State == "error":
		return CIStateFailed, "failed commit statuses"
	}
	return CIStatePending, ""
}

// CheckRun is one check run on a commit as GitHub reports it; Title and Summary are its output (KIN-106,
// untrusted text written by the CI).
type CheckRun struct {
	Name       string
	Status     string // queued | in_progress | completed | waiting | requested | pending
	Conclusion string // success | failure | neutral | cancelled | skipped | timed_out | action_required | stale | ...
	Title      string
	Summary    string
}

// maxCIDetail bounds the CI detail (the failed checks' names, bytes); maxCIOutput the failed checks' output told to a
// CI fix round, maxCheckTitle and maxCheckSummary one check's share of it at most (KIN-106).
const (
	maxCIDetail     = 2000
	maxCIOutput     = 3000
	maxCheckTitle   = 200
	maxCheckSummary = 1000
)

// CombineChecks is the CI state of a commit from its latest check runs (total: how many GitHub has, maybe more than
// were read): none when the commit has no check run at all; pending while none was read, one is not completed or
// some were not read (never green on a partial list); passed when every one concluded success, neutral or skipped;
// failed otherwise, with the failed checks named in detail ("name (conclusion)", bounded).
func CombineChecks(runs []CheckRun, total int) (state, detail string) {
	if len(runs) == 0 {
		if total == 0 {
			return CIStateNone, ""
		}
		return CIStatePending, ""
	}
	var failed []string
	pending := false
	for _, r := range runs {
		switch {
		case r.Status != "completed":
			pending = true
		case passed(r):
		default:
			failed = append(failed, checkName(r))
		}
	}
	switch {
	case len(failed) > 0:
		return CIStateFailed, truncate("failed checks: "+strings.Join(failed, ", "), maxCIDetail)
	case pending || total > len(runs):
		return CIStatePending, ""
	}
	return CIStatePassed, ""
}

// FailedOutput is what a CI fix round is told about the failed checks beyond their names (KIN-106): each one's
// output title and summary (untrusted text the CI wrote), the budget shared among them, all bounded. Only the
// implementer gets it: audit entries, block reasons and the API keep the names (a summary may echo log lines).
func FailedOutput(runs []CheckRun) string {
	var failed []CheckRun
	for _, r := range runs {
		if r.Status == "completed" && !passed(r) && (strings.TrimSpace(r.Title) != "" || strings.TrimSpace(r.Summary) != "") {
			failed = append(failed, r)
		}
	}
	if len(failed) == 0 {
		return ""
	}
	share := max(maxCIOutput/len(failed), 160)
	var b strings.Builder
	for _, r := range failed {
		part := "### " + checkName(r)
		if title := truncate(strings.TrimSpace(r.Title), maxCheckTitle); title != "" {
			part += ": " + title
		}
		if summary := truncate(strings.TrimSpace(r.Summary), maxCheckSummary); summary != "" {
			part += "\n" + summary
		}
		b.WriteString(truncate(part, share) + "\n\n")
	}
	return truncate(strings.TrimSpace(b.String()), maxCIOutput)
}

func passed(r CheckRun) bool {
	return r.Conclusion == "success" || r.Conclusion == "neutral" || r.Conclusion == "skipped"
}

func checkName(r CheckRun) string {
	return fmt.Sprintf("%s (%s)", truncate(strings.TrimSpace(r.Name), 100), truncate(r.Conclusion, 30))
}

// PullRequestState is a pull request as the merge needs it.
type PullRequestState struct {
	Number         int
	State          string // open | closed
	Merged         bool
	MergeCommitSHA string
	HeadRef        string
	HeadSHA        string
	Base           string
	MergedBy       string // the login of who merged it ("" when GitHub does not say)
	MergedByBot    bool   // an App merged it
	URL            string
	MergeableState string // clean | has_hooks | unstable | blocked | behind | dirty | draft | unknown ("" while computed)
}

// PullRequestMerge is the merge of a pull request as GitHub reports it (KIN-611): Merged only with its merge commit, a
// pull request closed without a merge is not merged. HeadSHA and Base are what was merged and where. ByPlatform: the
// platform's own App merged it.
type PullRequestMerge struct {
	Merged     bool
	Commit     string
	By         string
	ByPlatform bool
	HeadSHA    string
	Base       string
	URL        string
	// Integration is the repository's integration branch: where the platform's pull requests go.
	Integration string
}

// MergedOnGitHub is the answer to a merge the platform asked for when somebody else had merged the pull request, or
// it was merged at another commit or into another branch than asked: it is no merge of the platform's.
type MergedOnGitHub struct{ Merge PullRequestMerge }

func (m *MergedOnGitHub) Error() string {
	return fmt.Sprintf("the pull request was merged on GitHub at %s into %q", m.Merge.HeadSHA, m.Merge.Base)
}

// MergeRefusalReason says why GitHub refused a merge (KIN-364), for the UI or chat to render.
type MergeRefusalReason string

const (
	MergeRefusedCommitsDisabled  MergeRefusalReason = "merge_commits_disabled"
	MergeRefusedChangesRequested MergeRefusalReason = "changes_requested"
	MergeRefusedReviewRequired   MergeRefusalReason = "review_required"
	MergeRefusedCheckRequired    MergeRefusalReason = "check_required"
	MergeRefusedMergeQueue       MergeRefusalReason = "merge_queue"
	MergeRefusedBaseModified     MergeRefusalReason = "base_modified"
	MergeRefusedProtectedBranch  MergeRefusalReason = "protected_branch"
	// Permission and Forbidden are lasting refusals of the merge call itself (403, 404): the text names a missing right,
	// or it does not.
	MergeRefusedPermission MergeRefusalReason = "permission"
	MergeRefusedForbidden  MergeRefusalReason = "forbidden"
	// Closed and BaseChanged are what the pull request itself says before the merge is asked for (KIN-528).
	MergeRefusedClosed      MergeRefusalReason = "closed"
	MergeRefusedBaseChanged MergeRefusalReason = "base_changed"
	MergeRefusedUnknown     MergeRefusalReason = "unknown"
)

// MergeRefusal is a refused merge with its classified reason; it is an ErrNotMergeable. Message is GitHub's own
// text, bounded and without control characters (GitHub's answers carry no secrets).
type MergeRefusal struct {
	Reason  MergeRefusalReason
	Message string
}

func (r *MergeRefusal) Error() string {
	if r.Message == "" {
		return ErrNotMergeable.Error() + ": " + string(r.Reason)
	}
	return ErrNotMergeable.Error() + ": " + string(r.Reason) + ": " + r.Message
}

func (r *MergeRefusal) Unwrap() error { return ErrNotMergeable }

// MergeRefusalOf is the refusal inside err, if any.
func MergeRefusalOf(err error) (*MergeRefusal, bool) {
	var r *MergeRefusal
	return r, errors.As(err, &r)
}

// ClassifyMergeRefusal reads GitHub's 405 message leniently (case, wording drift); unknown texts stay unknown.
func ClassifyMergeRefusal(message string) MergeRefusalReason {
	m := strings.ToLower(message)
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(m, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("base branch was modified"):
		return MergeRefusedBaseModified
	case has("merge queue"):
		return MergeRefusedMergeQueue
	case has("merge commits are not allowed", "merge commit is not allowed", "merge commits not allowed"):
		return MergeRefusedCommitsDisabled
	case has("changes requested", "changes have been requested"):
		return MergeRefusedChangesRequested
	case has("approving review", "review is required", "reviews are required", "review required"):
		return MergeRefusedReviewRequired
	case has("status check", "check is expected", "checks are expected", "checks have not", "required check"):
		return MergeRefusedCheckRequired
	// "Protected branch update failed for …" is only GitHub's prefix: the rule follows it, so it says nothing by itself.
	case has("not authorized to push"):
		return MergeRefusedProtectedBranch
	}
	return MergeRefusedUnknown
}

var tokenLike = regexp.MustCompile(`(?i)(gh[pousr]_[A-Za-z0-9_]+|github_pat_[A-Za-z0-9_]+|bearer\s+\S+)`)

// BoundMergeMessage trims a GitHub message to one printable line of at most 200 runes: control and format
// characters (C1, bidi overrides, zero-width) are dropped and token-like strings are masked.
func BoundMergeMessage(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	s = tokenLike.ReplaceAllString(s, "[redacted]")
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > 200 {
		s = string(rs[:200])
	}
	return s
}
