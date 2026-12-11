package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

func TestCandidateKeys(t *testing.T) {
	t.Parallel()
	id := func() string { return "ab12cd34ef56" }
	for slug, want := range map[string][]domain.Key{
		"shop":             {"SHOP", "SHOP2", "SHOP3"},
		"a":                {"PA", "PA2"},
		"very-long-slug-x": {"VERYLONGSL", "VERYLONGS2"},
		"7":                {"P7", "P72"},
	} {
		got := candidateKeys(slug, id)
		for n, k := range want {
			if got[n] != k {
				t.Errorf("candidateKeys(%q)[%d] = %q, want %q", slug, n, got[n], k)
			}
		}
		for _, k := range got {
			if _, err := domain.ParseKey(string(k)); err != nil {
				t.Errorf("candidateKeys(%q) has invalid %q", slug, k)
			}
		}
		if last := got[len(got)-1]; last != "KAB12CD34E" {
			t.Errorf("random fallback = %q", last)
		}
	}
}
