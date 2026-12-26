package domain

import (
	"strings"
	"time"
)

// What the page of a YouTrack issue shows beyond the board's copy (KIN-378). It is read when somebody opens the issue and
// kept in memory for a short while, never in the database. Every text is untrusted.

// Bounds of one issue's details.
const (
	MaxDetailText        = 64 << 10 // the description, in bytes
	MaxDetailComment     = 16 << 10
	MaxDetailComments    = 100 // the newest ones
	MaxDetailAttachments = 100
	MaxDetailLinks       = 100
)

// IssueDetail is an issue's page.
type IssueDetail struct {
	Description     string
	DescriptionCut  bool
	Reporter        string
	Created         time.Time
	Comments        []DetailComment // oldest first
	CommentsOmitted int             // older ones that were not read
	Attachments     []DetailAttachment
	Links           []DetailLink
	Moved           bool // the issue has another id or project now
}

// DetailComment is a comment.
type DetailComment struct {
	Author     string
	At         time.Time
	Text       string
	Cut        bool
	Restricted bool // visible to some people only: for the Owner alone
}

// DetailAttachment names a file. Its address is left out: YouTrack signs it, and whoever has it may read the file.
type DetailAttachment struct {
	Name string
	Mime string
	Size int64
}

// DetailLink is a link to another issue, worded as seen from this one ("depends on").
type DetailLink struct {
	Relation   string
	Kind       LinkKind
	IssueID    string
	Summary    string
	Resolved   bool
	Restricted bool
}

// LinkKind says what a link means, as seen from the issue it was read with.
type LinkKind string

const (
	LinkParent    LinkKind = "parent"  // the issue is the parent of the other one
	LinkSubtask   LinkKind = "subtask" // the issue is a subtask of the other one
	LinkBlocks    LinkKind = "blocks"
	LinkBlockedBy LinkKind = "blocked_by"
	LinkRelates   LinkKind = "relates"
)

// LinkKindOf maps a YouTrack link type, by its name, and the link's direction (OUTWARD: the issue is the source). The name is
// the same in every language, the wording is not. Types other than Subtask and Depend only relate.
func LinkKindOf(typeName, direction string) LinkKind {
	var source, target LinkKind
	switch name := strings.TrimSpace(typeName); {
	case strings.EqualFold(name, "Subtask"):
		source, target = LinkParent, LinkSubtask
	case strings.EqualFold(name, "Depend"):
		source, target = LinkBlocks, LinkBlockedBy
	default:
		return LinkRelates
	}
	switch direction {
	case "OUTWARD":
		return source
	case "INWARD":
		return target
	}
	return LinkRelates
}

// Bounded returns the details within their bounds, the names on one line.
func (d IssueDetail) Bounded() IssueDetail {
	d.Description, d.DescriptionCut = cutText(d.Description, MaxDetailText)
	d.Reporter = boardName(d.Reporter)
	if n := len(d.Comments) - MaxDetailComments; n > 0 {
		d.Comments, d.CommentsOmitted = d.Comments[n:], d.CommentsOmitted+n
	}
	for i := range d.Comments {
		c := &d.Comments[i]
		c.Text, c.Cut = cutText(c.Text, MaxDetailComment)
		c.Author = boardName(c.Author)
	}
	d.Attachments = d.Attachments[:min(len(d.Attachments), MaxDetailAttachments)]
	for i := range d.Attachments {
		a := &d.Attachments[i]
		a.Name, a.Mime = clipRunes(OneLine(a.Name), MaxBoardText), boardName(a.Mime)
	}
	links := make([]DetailLink, 0, min(len(d.Links), MaxDetailLinks))
	for _, l := range d.Links {
		if id, err := NewIssueID(l.IssueID); err != nil || id != l.IssueID || len(links) == MaxDetailLinks {
			continue
		}
		l.Relation, l.Summary = boardName(l.Relation), clipRunes(OneLine(l.Summary), MaxBoardText)
		links = append(links, l)
	}
	d.Links = links
	return d
}

// ForMember leaves out what only some people see in YouTrack. An issue of another YouTrack project keeps its id and loses
// its title: the project's members need not see that project.
func (d IssueDetail) ForMember(shortName string) IssueDetail {
	comments := make([]DetailComment, 0, len(d.Comments))
	for _, c := range d.Comments {
		if !c.Restricted {
			comments = append(comments, c)
		}
	}
	links := make([]DetailLink, 0, len(d.Links))
	for _, l := range d.Links {
		if l.Restricted {
			continue
		}
		if !strings.HasPrefix(l.IssueID, shortName+"-") {
			l.Summary = ""
		}
		links = append(links, l)
	}
	d.Comments, d.Links = comments, links
	return d
}

func cutText(s string, n int) (string, bool) {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	if len(s) <= n {
		return s, false
	}
	return truncate(s, n), true
}
