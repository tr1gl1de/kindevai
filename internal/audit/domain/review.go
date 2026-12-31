package domain

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Security review (KIN-199): after Owner recovery the Owner reviews what was created while someone else may have
// held the account. The audit log is the source of truth for what was created, when and by whom; each object's
// current state comes from the context that owns it.

// ReviewType is a kind of object the review lists and can revoke.
type ReviewType string

const (
	ReviewAccount         ReviewType = "account"          // user.created, invitation.accepted → disable
	ReviewInvitation      ReviewType = "invitation"       // invitation.created → revoke
	ReviewEnrollmentToken ReviewType = "enrollment_token" // runner.token_created → revoke
	ReviewRunner          ReviewType = "runner"           // runner.enrolled → revoke
	ReviewShareLink       ReviewType = "share_link"       // artifact.share_created → revoke
)

// ReviewTypes are every reviewable type, in display order.
var ReviewTypes = []ReviewType{ReviewAccount, ReviewInvitation, ReviewEnrollmentToken, ReviewRunner, ReviewShareLink}

// ReviewState is an object's state now.
type ReviewState string

const (
	ReviewActive    ReviewState = "active"    // still grants access: can be revoked
	ReviewInactive  ReviewState = "inactive"  // revoked, disabled, used, expired or deleted
	ReviewProtected ReviewState = "protected" // cannot be revoked from here (an Owner account)
)

// ReviewCreationKinds are the audit kinds that create a reviewable object.
var ReviewCreationKinds = []string{"user.created", "invitation.accepted", "invitation.created", "runner.token_created",
	"runner.enrolled", "artifact.share_created"}

// ReviewChangeKinds are other security-relevant changes, listed read-only: sign-in methods, roles, approvals,
// policies, integrations and runner access that the Owner should check by hand.
var ReviewChangeKinds = []string{
	"user.enabled", "user.password_reset", "user.password_removed",
	"auth.passkey_registered", "telegram.linked",
	"telegram.connection_updated", // the proxy every Bot API call goes through, and when the bot polls
	"project.member_set", "project.member_starts_on", "autonomy.updated", "runner.approved", "runner.enabled", "runner.projects_changed",
	"risk_policy.updated", "risk_policy.reset", "routing.role_bound", "network.profile_created", "network.profile_updated",
	"network.profile_assigned", "integration.github_configured", "integration.youtrack_configured",
	"integration.youtrack_change_requested", // names the person; the change itself is made by the system once accepted
	"integration.github_change_requested",
	"integration.repository_added", "maintenance.disabled",
}

// Review window limits.
const (
	DefaultReviewWindow = 7 * 24 * time.Hour
	MaxRevokeItems      = 3000 // every reviewable object the review can list (6 kinds × 500 events)
)

// ErrInvalidReview: a bad window or revoke request.
var ErrInvalidReview = errors.New("invalid security review request")

// NewReviewWindow validates the start of the review window: zero means DefaultReviewWindow before now; it may not
// lie in the future. There is no lower bound: the events read per kind are capped (a takeover may be noticed late).
func NewReviewWindow(since, now time.Time) (time.Time, error) {
	if since.IsZero() {
		return now.Add(-DefaultReviewWindow).UTC(), nil
	}
	if since.After(now) {
		return time.Time{}, fmt.Errorf("%w: since is in the future", ErrInvalidReview)
	}
	return since.UTC(), nil
}

// ReviewRef names one reviewable object.
type ReviewRef struct {
	Type ReviewType
	ID   string
}

// NewReviewRef validates a reference from a revoke request.
func NewReviewRef(typ, id string) (ReviewRef, error) {
	for _, t := range ReviewTypes {
		if string(t) == typ && id != "" && len(id) <= MaxIDLen {
			return ReviewRef{Type: t, ID: id}, nil
		}
	}
	return ReviewRef{}, fmt.Errorf("%w: item %q %q", ErrInvalidReview, typ, id)
}

// ReviewItem is one object created in the window.
type ReviewItem struct {
	ReviewRef
	Label     string // login, role, hostname or file name captured by the audit entry
	CreatedAt time.Time
	Creator   Actor // who created it; for a runner, whoever created its enrollment token when known
	ProjectID string
	Details   map[string]string
	State     ReviewState
}

// ReviewItemOf turns an audit event that created a reviewable object into the item (false for other events).
func ReviewItemOf(e Event) (ReviewItem, bool) {
	d := e.Details
	item := func(t ReviewType, id, label string) (ReviewItem, bool) {
		if id == "" {
			return ReviewItem{}, false
		}
		return ReviewItem{ReviewRef: ReviewRef{Type: t, ID: id}, Label: label, CreatedAt: e.At, Creator: e.Actor,
			ProjectID: e.ProjectID, Details: map[string]string{}}, true
	}
	subject := func(prefix string) string {
		id, ok := strings.CutPrefix(e.Subject, prefix+":")
		if !ok {
			return ""
		}
		return id
	}
	switch e.Kind {
	case "user.created":
		return item(ReviewAccount, subject("user"), d["login"])
	case "invitation.accepted": // the account the invitation created; its creator is whoever invited
		it, ok := item(ReviewAccount, d["userId"], d["login"])
		it.Details["invitation"] = subject("invitation")
		return it, ok
	case "invitation.created":
		it, ok := item(ReviewInvitation, subject("invitation"), d["role"])
		it.Details["expiresAt"] = d["expiresAt"]
		return it, ok
	case "runner.token_created":
		it, ok := item(ReviewEnrollmentToken, subject("runner_enrollment"), "")
		it.Details["expiresAt"] = d["expiresAt"]
		return it, ok
	case "runner.enrolled":
		it, ok := item(ReviewRunner, subject("runner"), d["hostname"])
		it.Details["enrollment"] = d["enrollmentId"]
		it.Details["fingerprint"] = d["fingerprint"]
		return it, ok
	case "artifact.share_created":
		it, ok := item(ReviewShareLink, d["share"], d["name"])
		it.Details["task"] = subject("task")
		it.Details["expiresAt"] = d["expiresAt"]
		return it, ok
	}
	return ReviewItem{}, false
}

// ReviewItems turns creation events (any order) into items, oldest first, one per object. A runner's creator is
// the creator of the enrollment token it used, when that token is among the events: the runner itself is the
// audit actor of its enrollment.
func ReviewItems(events []Event) []ReviewItem {
	seen := map[ReviewRef]bool{}
	tokens := map[string]Actor{}
	sorted := slices.Clone(events)
	slices.SortFunc(sorted, func(a, b Event) int { return cmp.Compare(a.ID, b.ID) }) // ids order events
	var out []ReviewItem
	for _, e := range sorted {
		it, ok := ReviewItemOf(e)
		if !ok || seen[it.ReviewRef] {
			continue
		}
		seen[it.ReviewRef] = true
		if it.Type == ReviewEnrollmentToken {
			tokens[it.ID] = it.Creator
		}
		out = append(out, it)
	}
	for i := range out {
		if out[i].Type == ReviewRunner {
			if c, ok := tokens[out[i].Details["enrollment"]]; ok {
				out[i].Creator = c
			}
		}
	}
	return out
}
