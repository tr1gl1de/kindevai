package domain

import (
	"slices"
	"testing"
)

// The copy keeps only the links that are ever counted: typed ones to issues of the same project, once each.
func TestBoardIssueKeepsOnlyOwnTypedLinks(t *testing.T) {
	t.Parallel()
	got, ok := BoardIssue{ID: "SHOP-1", Project: "SHOP", Updated: 1, Links: []BoardLink{
		{Kind: LinkSubtask, IssueID: "SHOP-9"}, {Kind: LinkBlocks, IssueID: "SHOP-3"}, {Kind: LinkBlocks, IssueID: "SHOP-3"},
		{Kind: LinkRelates, IssueID: "SHOP-4"}, {Kind: LinkBlocks, IssueID: "OPS-1"}, {Kind: LinkBlocks, IssueID: "SHOP-1"},
		{Kind: LinkParent, IssueID: "not an id"}, {Kind: LinkParent, IssueID: "SHOP-2"},
	}}.Of("SHOP")
	want := []BoardLink{{Kind: LinkBlocks, IssueID: "SHOP-3"}, {Kind: LinkParent, IssueID: "SHOP-2"}, {Kind: LinkSubtask, IssueID: "SHOP-9"}}
	if !ok || !slices.Equal(got.Links, want) {
		t.Fatalf("links %+v", got.Links)
	}
}
