package domain

import (
	"regexp"
	"time"
)

// Reading whole issues for the import into the built-in board (KIN-252). Every text is untrusted.

// MaxExportTags bounds the tags read of one issue.
const MaxExportTags = 100

var internalIDRE = regexp.MustCompile(`^[0-9]{1,10}-[0-9]{1,12}$`)

// NewInternalIssueID validates YouTrack's internal issue id such as "2-1234". The format keeps it safe in URL paths.
func NewInternalIssueID(s string) (string, error) {
	if !internalIDRE.MatchString(s) {
		return "", invalid("issueId", "issue_format")
	}
	return s, nil
}

// ExportedIssue is an issue with everything the board can keep. A list page fills ID, Key, Project, State,
// Attachments and Restricted only.
type ExportedIssue struct {
	ID              string // internal id: stable when the issue moves to another project
	Key             string // readable id
	Project         string // short name
	State           string
	Priority        string
	EstimateMinutes *int
	Summary         string
	Description     string
	Tags            []string
	Attachments     int  // how many files it has
	Restricted      bool // visible to some people only
	Resolved        bool
	Links           []ExportedLink
	Comments        []ExportedComment // oldest first
	CommentsOmitted int               // older comments that were not read
}

// ExportedLink is a link to another issue as seen from the issue: Outward when the issue is the link's source.
type ExportedLink struct {
	To             string // internal id
	Outward        bool
	Type           string
	SourceToTarget string
	TargetToSource string
}

// ExportedComment is a comment of an issue.
type ExportedComment struct {
	Author     string // display name, or the login
	At         time.Time
	Text       string
	Restricted bool
}
