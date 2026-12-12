package domain

import "regexp"

// IssueProvider is the tracker a task's issue lives in (RFC KB KIN-A-34 §3.2): YouTrack, the local tracker, or
// none for a manual task without a card.
type IssueProvider string

const (
	IssueProviderNone     IssueProvider = ""
	IssueProviderYouTrack IssueProvider = "youtrack"
	IssueProviderLocal    IssueProvider = "local"
)

// IssueRef names the tracker issue a task came from. It replaces the YouTrack-only Task.YouTrackIssue: the
// workflow stays provider-neutral and the IssueSync / IssueContextSource ports are routed by Provider (KIN-242).
// The key's format belongs to the provider: YouTrack keeps its own, a local card is "<KEY>-<n>".
type IssueRef struct {
	Provider IssueProvider
	Key      string
}

var localIssueRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,9}$`)

// YouTrackRef is the reference of a YouTrack issue.
func YouTrackRef(key string) IssueRef { return IssueRef{Provider: IssueProviderYouTrack, Key: key} }

// LocalRef is the reference of a local tracker card.
func LocalRef(key string) IssueRef { return IssueRef{Provider: IssueProviderLocal, Key: key} }

// IsZero reports a task without an issue.
func (r IssueRef) IsZero() bool { return r == IssueRef{} }

// String is the issue's human key ("" without an issue): PR titles and prompts use it.
func (r IssueRef) String() string { return r.Key }

// Validate checks the key against the provider's format.
func (r IssueRef) Validate() error {
	switch r.Provider {
	case IssueProviderNone:
		if r.Key == "" {
			return nil
		}
	case IssueProviderYouTrack:
		if youtrackIssueRe.MatchString(r.Key) {
			return nil
		}
	case IssueProviderLocal:
		if localIssueRe.MatchString(r.Key) {
			return nil
		}
	}
	return invalid("issue", "issue_format")
}

// Label names the issue in prompts: "YouTrack issue" or the neutral "Tracker issue" of a local card.
func (r IssueRef) Label() string {
	if r.Provider == IssueProviderYouTrack {
		return "YouTrack issue"
	}
	return "Tracker issue"
}

// FenceSource is the <untrusted source=…> of the issue's text in a prompt (KIN-242): YouTrack keeps its own, a
// local card's text is fenced as the neutral tracker-issue.
func (r IssueRef) FenceSource() string {
	if r.Provider == IssueProviderYouTrack {
		return "youtrack-issue"
	}
	return "tracker-issue"
}

// Issue is the task's issue reference (KIN-242): its YouTrack issue, or its local card (LocalIssueKey, read with the
// task from the tracker), or none.
func (t Task) Issue() IssueRef {
	switch {
	case t.YouTrackIssue != "":
		return YouTrackRef(t.YouTrackIssue)
	case t.LocalIssueKey != "":
		return LocalRef(t.LocalIssueKey)
	}
	return IssueRef{}
}
