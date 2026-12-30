package domain

import (
	"strings"
	"time"
)

// LinkKind is the kind of a link between two cards.
type LinkKind string

const (
	// LinkBlocks: From blocks To; the agent does not start To while From is not done (owner decision §12-5).
	LinkBlocks LinkKind = "blocks"
	// LinkRelates: informational, symmetric (stored once, From < To).
	LinkRelates LinkKind = "relates"
	// LinkParent: From is the parent of To, its subtask. A card has one parent at most and is never above itself; the
	// link blocks nothing.
	LinkParent LinkKind = "parent"
)

// The kinds that LinkBlocks and LinkParent read as from their To end. They are never stored.
const (
	kindBlockedBy = "blocked_by"
	kindSubtask   = "subtask"
)

// Link between two cards of one project.
type Link struct {
	From, To  string
	Kind      LinkKind
	CreatedBy string
	CreatedAt time.Time
}

// NewLink validates a link and normalises a relates link's direction.
func NewLink(from, to string, kind LinkKind) (Link, error) {
	switch {
	case kind != LinkBlocks && kind != LinkRelates && kind != LinkParent:
		return Link{}, invalid("kind", "link_kind")
	case from == "" || to == "":
		return Link{}, invalid("to", "issue_required")
	case from == to:
		return Link{}, invalid("to", "self_link")
	}
	if kind == LinkRelates && strings.Compare(from, to) > 0 {
		from, to = to, from
	}
	return Link{From: from, To: to, Kind: kind}, nil
}

// NewLinkFrom validates a link as it reads from the card self: self blocks, is blocked_by, is the parent of, is a subtask of
// or relates to other.
func NewLinkFrom(self, other, kind string) (Link, error) {
	switch kind {
	case kindBlockedBy:
		return NewLink(other, self, LinkBlocks)
	case kindSubtask:
		return NewLink(other, self, LinkParent)
	}
	return NewLink(self, other, LinkKind(kind))
}

// KindFrom is the link's kind as it reads from the card self, one of its ends: blocks, blocked_by, parent (self is the
// parent), subtask (self is the subtask) or relates.
func (l Link) KindFrom(self string) string {
	switch {
	case l.Kind == LinkBlocks && l.To == self:
		return kindBlockedBy
	case l.Kind == LinkParent && l.To == self:
		return kindSubtask
	}
	return string(l.Kind)
}

// CheckParent refuses parent as the parent of child when child has another one (ErrHasParent) or is above parent itself
// (ErrParentCycle); parents maps the subtasks of the project to their parents.
func CheckParent(parent, child string, parents map[string]string) error {
	seen := map[string]bool{}
	for id := parent; id != "" && !seen[id]; id = parents[id] {
		if id == child {
			return ErrParentCycle
		}
		seen[id] = true
	}
	if p := parents[child]; p != "" && p != parent {
		return ErrHasParent
	}
	return nil
}

// CheckBlocksCycle refuses "from blocks to" when to already blocks from, directly or transitively; blocks(id)
// returns the cards id blocks.
func CheckBlocksCycle(from, to string, blocks func(id string) []string) error {
	seen := map[string]bool{}
	stack := []string{to}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == from {
			return ErrLinkCycle
		}
		if seen[id] || len(seen) > MaxIssuesPerProject {
			continue
		}
		seen[id] = true
		stack = append(stack, blocks(id)...)
	}
	return nil
}
