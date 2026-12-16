package domain

import (
	"strings"
	"testing"
)

func TestWithSection(t *testing.T) {
	t.Parallel()
	const a, b = "<!-- pr-links -->\none\n<!-- /pr-links -->", "<!-- pr-links -->\ntwo\n<!-- /pr-links -->"
	const legacy = "<!-- kindevai:task -->\none\n<!-- /kindevai:task -->"
	for name, tc := range map[string]struct{ body, want string }{
		"empty":                        {"", b + "\n"},
		"after the text":               {"Hello\r\n", "Hello\n\n" + b + "\n"},
		"replaced, people's text kept": {"Before\n\n" + a + "\n\nAfter", "Before\n\n" + b + "\n\nAfter"},
		"legacy marks replaced":        {"Before\n\n" + legacy + "\n\nAfter", "Before\n\n" + b + "\n\nAfter"},
		"end mark lost":                {"Before\n<!-- pr-links -->\none", "Before\n<!-- pr-links -->\none\n\n" + b + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := WithSection(tc.body, " two\n")
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			if WithSection(got, "two") != got {
				t.Fatal("writing the same section again changes the body")
			}
		})
	}
}

// Review of KIN-438: the hidden marks carry no product name; descriptions the platform wrote before keep being
// recognised.
func TestMarksAreNeutralAndLegacyOnesAreRead(t *testing.T) {
	t.Parallel()
	signed := SignReleaseText("Release: dev → main", "text")
	if strings.Contains(signed, "kindevai") || !strings.Contains(signed, "<!-- release-digest ") ||
		!ReleaseTextIsOurs("Release: dev → main", signed) {
		t.Fatalf("release text %q", signed)
	}
	legacy := strings.Replace(signed, "<!-- release-digest ", "<!-- kindevai:release ", 1)
	if !ReleaseTextIsOurs("Release: dev → main", legacy) {
		t.Fatal("a legacy release marker is not recognised")
	}
	if strings.Contains(WithSection("x", "y"), "kindevai") {
		t.Fatal("section marks carry the product name")
	}
}

// Review of KIN-438: the platform rewrites an agent pull request's text only while it is exactly as the platform wrote
// it; its links section may follow and is kept; a forged mark in the text is dropped.
func TestPullTextIsOursUntilAPersonEditsIt(t *testing.T) {
	t.Parallel()
	body := SignPullText("KIN-7: Form", "## What\nThe form.")
	if strings.Contains(body, "kindevai") || !PullTextIsOurs("KIN-7: Form", body) {
		t.Fatalf("signed %q", body)
	}
	linked := WithSection(body, "1. **this pull request**")
	if !PullTextIsOurs("KIN-7: Form", linked) {
		t.Fatal("the links section makes the text a person's")
	}
	if PullTextIsOurs("KIN-7: Form (edited)", linked) || PullTextIsOurs("KIN-7: Form", strings.Replace(linked, "The form", "A form", 1)) ||
		PullTextIsOurs("KIN-7: Form", "## What\nThe form.") {
		t.Fatal("an edited or unsigned text counts as the platform's")
	}
	next := UpdatedPullBody(linked, SignPullText("KIN-7: Form v2", "Better."))
	if !PullTextIsOurs("KIN-7: Form v2", next) || !strings.Contains(next, "1. **this pull request**") || strings.Contains(next, "The form") {
		t.Fatalf("updated %q", next)
	}
	forged := SignPullText("t", "a <!-- pr-links --> b <!-- pr-digest 00 -->")
	if strings.Count(forged, "<!--") != 1 {
		t.Fatalf("forged marks kept: %q", forged)
	}
}
