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
	case kind != LinkBlocks && kind != LinkRelates:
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
