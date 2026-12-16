package domain

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The commit identity (KIN-438): who the runner's commits (work left uncommitted, a merge) and the agent's own commits
// are by. The runner's operator sets it (--commit-identity), else it is the operator's global git identity, else the
// GitHub App's bot the Control Plane names, else NeutralIdentity; never a product name of the platform.

// Identity is a git author/committer.
type Identity struct {
	Name  string
	Email string
}

// NeutralIdentity is the last fallback: no product name, and an address in a reserved domain that belongs to nobody
// (an address at users.noreply.github.com would credit a real GitHub account).
var NeutralIdentity = Identity{Name: "Agent", Email: "agent@noreply.invalid"}

// ErrInvalidIdentity: not "Name <email>".
var ErrInvalidIdentity = errors.New(`invalid commit identity: want "Name <email>"`)

var (
	identityRe = regexp.MustCompile(`^\s*([^<>]+?)\s*<([^<>\s]+)>\s*$`)
	emailRe    = regexp.MustCompile(`^[^\s<>@]+@[^\s<>@]+$`)
)

// ParseIdentity reads "Name <email>".
func ParseIdentity(s string) (Identity, error) {
	m := identityRe.FindStringSubmatch(s)
	if m == nil {
		return Identity{}, ErrInvalidIdentity
	}
	id := Identity{Name: m[1], Email: m[2]}
	if !id.Valid() {
		return Identity{}, ErrInvalidIdentity
	}
	return id, nil
}

// Valid reports a name of at most 100 printable characters without angle brackets and an e-mail address of at most
// 254 bytes.
func (i Identity) Valid() bool {
	if i.Name == "" || utf8.RuneCountInString(i.Name) > 100 || strings.ContainsAny(i.Name, "<>") ||
		strings.TrimSpace(i.Name) != i.Name || len(i.Email) > 254 || !emailRe.MatchString(i.Email) {
		return false
	}
	for _, r := range i.Name + i.Email {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// String is "Name <email>".
func (i Identity) String() string { return i.Name + " <" + i.Email + ">" }

// Effective is the runner's identity when it has one, else the bot's, else NeutralIdentity.
func Effective(runner, bot Identity) Identity {
	switch {
	case runner.Valid():
		return runner
	case bot.Valid():
		return bot
	}
	return NeutralIdentity
}

// vendorAddresses are the no-reply addresses AI CLIs credit their model with: such a trailer is the agent's own and
// stays.
var vendorAddresses = []string{"noreply@anthropic.com", "noreply@openai.com"}

var trailerRe = regexp.MustCompile(`(?i)^\s*(co-authored-by|signed-off-by|reviewed-by|acked-by)\s*:\s*(.*)$`)

// CleanMessage drops the attribution trailers (Co-authored-by, Signed-off-by, Reviewed-by, Acked-by) that name anyone
// but who or an AI vendor's no-reply address; every other line stays as written. changed reports a drop.
func CleanMessage(msg string, who Identity) (string, bool) {
	lines := strings.Split(msg, "\n")
	out := lines[:0]
	changed := false
	for _, l := range lines {
		if m := trailerRe.FindStringSubmatch(l); m != nil && !allowedCredit(m[2], who) {
			changed = true
			continue
		}
		out = append(out, l)
	}
	if !changed {
		return msg, false
	}
	s := strings.Join(out, "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimRight(s, "\n") + "\n", true
}

func allowedCredit(value string, who Identity) bool {
	i, j := strings.LastIndex(value, "<"), strings.LastIndex(value, ">")
	if i < 0 || j < i {
		return false
	}
	email := strings.ToLower(strings.TrimSpace(value[i+1 : j]))
	if email == strings.ToLower(who.Email) {
		return true
	}
	for _, v := range vendorAddresses {
		if email == v {
			return true
		}
	}
	return false
}
