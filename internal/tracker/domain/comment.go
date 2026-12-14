package domain

import (
	"regexp"
	"strings"
	"time"
)

// AuthorKind says who wrote a comment. Agent comments are untrusted model output and never change card fields
// other than the move the state map makes.
type AuthorKind string

const (
	AuthorUser   AuthorKind = "user"
	AuthorAgent  AuthorKind = "agent"
	AuthorSystem AuthorKind = "system"
)

// Comment on a card. TaskID links an agent's comment to its workflow task.
type Comment struct {
	ID         string
	IssueID    string
	AuthorKind AuthorKind
	AuthorID   string
	TaskID     string
	Body       string // Markdown, untrusted
	CreatedAt  time.Time
	EditedAt   *time.Time
	DeletedAt  *time.Time
}

// Validate checks the comment.
func (c Comment) Validate() error {
	switch {
	case c.AuthorKind != AuthorUser && c.AuthorKind != AuthorAgent && c.AuthorKind != AuthorSystem:
		return invalid("authorKind", "author_kind")
	case strings.TrimSpace(c.Body) == "" || len(c.Body) > MaxCommentBytes || !printable(c.Body, MaxCommentBytes):
		return invalid("body", "comment_format")
	}
	return nil
}

// Label of a project; cards carry up to MaxLabels.
type Label struct {
	ID        string
	ProjectID string
	Name      string
	Color     string // #rrggbb
}

var colorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Validate checks the label (the schema checks the same).
func (l Label) Validate() error {
	if !singleLine(strings.TrimSpace(l.Name), MaxLabelNameLen) {
		return invalid("name", "label_name")
	}
	if !colorRe.MatchString(l.Color) {
		return invalid("color", "label_color")
	}
	return nil
}
