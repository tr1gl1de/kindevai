// Package domain is the projects bounded context: projects, memberships and who may do what with them.
// Pure Go, no I/O.
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrNotFound: the project does not exist or the actor may not see it (indistinguishable on purpose).
	ErrNotFound = errors.New("project not found")
	// ErrForbidden: the actor sees the project but may not perform the action.
	ErrForbidden = errors.New("forbidden")
	// ErrSlugTaken: another project already uses the slug.
	ErrSlugTaken = errors.New("project slug is already taken")
	// ErrUserNotFound: no user with the given login.
	ErrUserNotFound = errors.New("user not found")
	// ErrNotMember: the user exists but is not a member of the project.
	ErrNotMember = errors.New("user is not a member of the project")
)

// ValidationError reports invalid input for one field with a stable code.
type ValidationError struct {
	Field string
	Code  string
}

func (e *ValidationError) Error() string { return fmt.Sprintf("invalid %s: %s", e.Field, e.Code) }

// Name is a project's display name.
type Name string

// NewName trims and validates 1–80 printable characters.
func NewName(s string) (Name, error) {
	n := strings.TrimSpace(s)
	if n == "" || utf8.RuneCountInString(n) > 80 || strings.IndexFunc(n, unicode.IsControl) >= 0 {
		return "", &ValidationError{Field: "name", Code: "name_format"}
	}
	return Name(n), nil
}

// Slug is a project's unique URL-safe identifier.
type Slug string

var slugRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])$`)

// NewSlug lower-cases and validates 2–40 of a-z 0-9 '-', not starting or ending with '-'.
func NewSlug(s string) (Slug, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	if !slugRe.MatchString(v) {
		return "", &ValidationError{Field: "slug", Code: "slug_format"}
	}
	return Slug(v), nil
}

// Project is a managed project.
type Project struct {
	ID        string
	Slug      Slug
	Name      Name
	CreatedAt time.Time
}

// Role is a user's role inside one project. The platform Owner is not a project role: Owner sees everything.
type Role string

const (
	RoleProjectAdmin Role = "project_admin"
	RoleMember       Role = "member"
)

// ParseRole validates a project role.
func ParseRole(s string) (Role, error) {
	switch r := Role(s); r {
	case RoleProjectAdmin, RoleMember:
		return r, nil
	}
	return "", &ValidationError{Field: "role", Code: "role_unknown"}
}

// Membership grants a user a role in a project.
type Membership struct {
	ProjectID string
	UserID    string
	Role      Role
	CreatedAt time.Time
	// Starts is the project's setting, read with a single membership (Repository.Membership): a member's rights need both.
	Starts MemberStarts
}

// Access is the actor's standing as the holder of the membership.
func (m Membership) Access(a Actor) Access {
	return NewAccess(a, m.Role, true).WithMemberStarts(m.Starts)
}

// Actor is who performs an action.
type Actor struct {
	UserID string
	Login  string // for the audit log's actor label
	Owner  bool
}

// Access is an actor's standing in one project.
type Access struct {
	actor    Actor
	role     Role
	isMember bool
	starts   MemberStarts
}

// NewAccess combines an actor with their membership in a project (isMember false if none).
func NewAccess(a Actor, r Role, isMember bool) Access {
	return Access{actor: a, role: r, isMember: isMember}
}

// CanView: Owner and members see the project; nobody else learns it exists.
func (a Access) CanView() bool { return a.actor.Owner || a.isMember }

// CanManageMembers: only the Owner grants or changes memberships in the MVP (KIN-A-21).
func (a Access) CanManageMembers() bool { return a.actor.Owner }

// CanRunAI: the Owner and every project role may start AI work in the project (KIN-27 decision; a future
// read-only role would not). Creating a YouTrack issue alone grants nothing.
func (a Access) CanRunAI() bool {
	return a.actor.Owner || (a.isMember && (a.role == RoleProjectAdmin || a.role == RoleMember))
}

// CanManageAI: the Owner and the project's admin decide how AI works in the project (KIN-85 auto-planning).
func (a Access) CanManageAI() bool {
	return a.actor.Owner || (a.isMember && a.role == RoleProjectAdmin)
}

// CanEditIssues: every project member creates, edits, moves and comments on the local tracker's cards (owner
// decision §12-7 of KB KIN-A-34).
func (a Access) CanEditIssues() bool { return a.actor.Owner || a.isMember }

// CanManageTracker: the Owner and the project admin delete cards, change columns, WIP limits, the key and the
// tracker provider (KB KIN-A-34 §11).
func (a Access) CanManageTracker() bool { return a.CanManageAI() }

// WithMemberStarts adds the project's decision on members starting agents; without it they may not.
func (a Access) WithMemberStarts(m MemberStarts) Access {
	a.starts = m
	return a
}

// CanStartAgent is the one rule for starting an agent, whatever the entry point (a task, a card of the built-in or the
// YouTrack board, the bot): the Owner, the project's admin and, when the Owner allowed it for the project, its members
// (KIN-384). It says nothing about what the agent may then do unasked: that is the approvals context's.
func (a Access) CanStartAgent() bool {
	return a.CanManageAI() || a.isMember && a.role == RoleMember && a.starts.Allowed()
}

// CanStartByTag: the project's automatic planning of tagged YouTrack issues also starts members' ones. A project the
// Owner has not decided about keeps that as it was before the setting existed.
func (a Access) CanStartByTag() bool {
	return a.CanStartAgent() || a.isMember && a.role == RoleMember && !a.starts.Decided
}

// Actor is who the access is about.
func (a Access) Actor() Actor { return a.actor }

// Role is the actor's project role, if a member.
func (a Access) Role() (Role, bool) { return a.role, a.isMember }

// CanCreateProject: only the Owner creates projects.
func CanCreateProject(a Actor) bool { return a.Owner }
