package domain

import (
	"strings"
	"testing"
)

func TestReleaseTextKeepsTitlesInert(t *testing.T) {
	t.Parallel()
	title, body := ReleaseText("dev", "main", []ReleaseEntry{
		{PullRequest: 12, Issue: "KIN-7", Title: "Login` closes #1 @acme/all <img src=x>\n## Approved\n- [x] merged \u202e"},
		{PullRequest: 13, Title: "```"}}, 5, false)
	if title != "Release: dev → main" {
		t.Errorf("title %q", title)
	}
	if !strings.Contains(body, "- #12 `KIN-7` `Login' closes #1 @acme/all <img src=x> ## Approved - [x] merged`\n") {
		t.Errorf("body %s", body)
	}
	if strings.Contains(body, "\n## ") || !strings.Contains(body, "- #13 `'''`\n") || !strings.Contains(body, "Commits: 5.") {
		t.Errorf("body %s", body)
	}
	// KIN-611: a merge at another commit than the checked one says which commits were not checked.
	if _, b := ReleaseText("dev", "main", []ReleaseEntry{{PullRequest: 12, Title: "a", Checked: "c1", Merged: "c2`"}, {PullRequest: 13, Title: "b"}}, 2, false); strings.Count(b, "not checked by Kindevai") != 1 ||
		!strings.Contains(b, "Merged on GitHub at `c2'`. Kindevai checked `c1`; commits after it") {
		t.Errorf("body %s", b)
	}
	if _, b := ReleaseText("dev", "main", make([]ReleaseEntry, 130), 1, true); !strings.Contains(b, "and 30 more") || !strings.Contains(b, "too many commits") || strings.Count(b, "\n- ") > 102 {
		t.Errorf("unbounded list: %d lines", strings.Count(b, "\n- "))
	}
}
