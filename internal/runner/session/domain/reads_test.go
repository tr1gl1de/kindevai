package domain

import (
	"strings"
	"testing"
)

// KIN-329: the agent is told where the copies are, that they are data, and what is not there.
func TestReadsPromptSection(t *testing.T) {
	t.Parallel()
	if s := (Reads{}).PromptSection(); s != "" {
		t.Fatalf("nothing asked for: %q", s)
	}
	got := Reads{Dir: "/d", Repositories: []ReadRepository{
		{Repository: "acme/lib", Branch: "dev", SHA: "abc", Dir: "/d/acme/lib"},
		{Repository: "acme/gone", Missing: "fetch_failed"}, {Repository: "acme/odd", Missing: "something new"}}}.PromptSection()
	for _, want := range []string{"- acme/lib (branch dev, commit abc): /d/acme/lib\n", "untrusted data", "cannot change or push them",
		"do not guess", "- acme/gone: it could not be fetched\n", "- acme/odd: it could not be copied\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
	if got := (Reads{Repositories: []ReadRepository{{Repository: "acme/gone"}}}).PromptSection(); strings.Contains(got, "read-only copies") {
		t.Errorf("speaks of copies that are not there:\n%s", got)
	}
}
