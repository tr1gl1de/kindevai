package domain

import "slices"

// NotificationType is a kind of Telegram notification a user can turn off.
type NotificationType string

const (
	NotifyApprovalRequested NotificationType = "approval_requested" // an approval waits for the Owner
	NotifyAlertRaised       NotificationType = "alert_raised"       // a new or escalated alert
	NotifyTaskFinished      NotificationType = "task_finished"      // a task failed, or completed without a merge (KIN-62)
	// Task lifecycle events (KIN-144).
	NotifyTaskPROpened     NotificationType = "task_pr_opened"    // the task's pull request into dev was opened
	NotifyTaskMerged       NotificationType = "task_merged"       // the task's work was merged into dev
	NotifyTaskNeedsInput   NotificationType = "task_needs_input"  // a plan revision waits for review, or the AI answered
	NotifyTaskBlocked      NotificationType = "task_blocked"      // the task entered BLOCKED
	NotifyArtifactReturned NotificationType = "artifact_returned" // the agent returned files
)

// NotificationTypes lists every type, in display order.
var NotificationTypes = []NotificationType{NotifyApprovalRequested, NotifyAlertRaised, NotifyTaskFinished,
	NotifyTaskPROpened, NotifyTaskMerged, NotifyTaskNeedsInput, NotifyTaskBlocked, NotifyArtifactReturned}

// MaxMutedProjects bounds the muted project list of one user.
const MaxMutedProjects = 500

// Language of a user's notifications.
type Language string

const (
	LangEN Language = "en"
	LangRU Language = "ru"
)

// Preferences are a user's notification settings. Everything is on by default; the language defaults to English
// until the user saves the settings (the web UI saves its current language).
type Preferences struct {
	UserID   string
	Language Language
	Disabled []NotificationType
	// MutedProjects get no task events (KIN-144); approvals and critical alerts are never muted.
	MutedProjects []string
}

// DefaultPreferences are the settings of a user who never changed them.
func DefaultPreferences(userID string) Preferences {
	return Preferences{UserID: userID, Language: LangEN}
}

// NewPreferences validates a user's settings. Whether the user may mute each project is the caller's check.
func NewPreferences(userID, language string, disabled []NotificationType, muted []string) (Preferences, error) {
	l := Language(language)
	if l != LangEN && l != LangRU {
		return Preferences{}, &ValidationError{Field: "language", Code: "invalid"}
	}
	out := make([]NotificationType, 0, len(disabled))
	for _, t := range disabled {
		if !slices.Contains(NotificationTypes, t) {
			return Preferences{}, &ValidationError{Field: "disabled", Code: "unknown_type"}
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(muted) > MaxMutedProjects {
		return Preferences{}, &ValidationError{Field: "mutedProjects", Code: "too_many"}
	}
	ms := make([]string, 0, len(muted))
	for _, id := range muted {
		if id == "" || len(id) > 64 {
			return Preferences{}, &ValidationError{Field: "mutedProjects", Code: "invalid"}
		}
		if !slices.Contains(ms, id) {
			ms = append(ms, id)
		}
	}
	return Preferences{UserID: userID, Language: l, Disabled: out, MutedProjects: ms}, nil
}

// Muted reports whether the user muted the project's task events.
func (p Preferences) Muted(projectID string) bool {
	return projectID != "" && slices.Contains(p.MutedProjects, projectID)
}

// Wants reports whether the user receives notifications of type t.
func (p Preferences) Wants(t NotificationType) bool { return !slices.Contains(p.Disabled, t) }
