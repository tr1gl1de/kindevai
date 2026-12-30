package domain

import (
	"cmp"
	"slices"
	"strings"
)

// What the lists say about an issue's links in numbers (KIN-688). The copy keeps of each link only its meaning and the other
// issue's id; whether that one is finished or restricted is read from its own copy when the list is asked for, so it is as
// fresh as the list itself.

// MaxBoardLinks bounds the links the copy keeps of one issue.
const MaxBoardLinks = 500

// BoardLink is a link as the copy keeps it; Kind is what it means as seen from the issue that holds it.
type BoardLink struct {
	Kind    LinkKind `json:"k"`
	IssueID string   `json:"id"`
}

// ownLinks are the links that are ever counted: typed ones to other issues of the same project (one of another project is
// never counted, KIN-688), once each, in a stable order so that an unchanged issue compares equal.
func ownLinks(self, shortName string, links []BoardLink) []BoardLink {
	out := []BoardLink{}
	for _, l := range links {
		id, err := NewIssueID(l.IssueID)
		if l.Kind == LinkRelates || err != nil || id != l.IssueID || id == self || !strings.HasPrefix(id, shortName+"-") {
			continue
		}
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b BoardLink) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.IssueID, b.IssueID))
	})
	out = slices.Compact(out)
	return out[:min(len(out), MaxBoardLinks)]
}

// IssueKey names an issue of a project's copy.
type IssueKey struct{ ProjectID, IssueID string }

// LinkState is a link of an issue to one the reader may see, with whether either end is finished.
type LinkState struct {
	Issue                  IssueKey
	Kind                   LinkKind
	SelfResolved, Resolved bool
}

// Relations is an issue's links in numbers.
type Relations struct {
	BlockedBy    int // unfinished issues blocking it
	Blocks       int // unfinished issues it blocks while it is unfinished itself
	Subtasks     int
	SubtasksDone int
	Parent       bool
}

// SummarizeLinks counts the links of each issue; one with nothing to count has no entry.
func SummarizeLinks(states []LinkState) map[IssueKey]Relations {
	out := map[IssueKey]Relations{}
	for _, s := range states {
		r := out[s.Issue]
		switch {
		case s.Kind == LinkBlockedBy && !s.Resolved:
			r.BlockedBy++
		case s.Kind == LinkBlocks && !s.SelfResolved && !s.Resolved:
			r.Blocks++
		case s.Kind == LinkParent:
			r.Subtasks++
			if s.Resolved {
				r.SubtasksDone++
			}
		case s.Kind == LinkSubtask:
			r.Parent = true
		default:
			continue
		}
		out[s.Issue] = r
	}
	return out
}
