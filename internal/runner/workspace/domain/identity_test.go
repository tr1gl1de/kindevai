package domain

import (
	"strings"
	"testing"
)

// Review of KIN-438: a commit identity is "Name <email>" without anything git or a log could misread; the neutral
// fallback names no product.
func TestParseIdentity(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Identity{
		"Ann Dev <ann@example.com>": {"Ann Dev", "ann@example.com"},
		"  Bot  <b@x.io> ":          {"Bot", "b@x.io"},
	} {
		got, err := ParseIdentity(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "Ann", "<a@b.c>", "Ann <a@b.c", "Ann <ab.c>", "A\nB <a@b.c>", "Ann <a@b.c> x",
		"Ann <a b@c.d>", "A<n <a@b.c>", strings.Repeat("a", 300) + " <a@b.c>"} {
		if _, err := ParseIdentity(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if !NeutralIdentity.Valid() || strings.Contains(strings.ToLower(NeutralIdentity.String()), "kindevai") {
		t.Fatalf("neutral identity %v", NeutralIdentity)
	}
	if got := Effective(Identity{}, Identity{Name: "app[bot]", Email: "app[bot]@users.noreply.github.com"}); got.Name != "app[bot]" {
		t.Fatalf("bot fallback %v", got)
	}
	if got := Effective(Identity{Name: "Ann", Email: "ann@example.com"}, Identity{Name: "b", Email: "b@x.y"}); got.Name != "Ann" {
		t.Fatalf("runner identity first %v", got)
	}
	if got := Effective(Identity{Name: "x\n", Email: "bad"}, Identity{}); got != NeutralIdentity {
		t.Fatalf("neutral fallback %v", got)
	}
}

// Review of KIN-438: attribution trailers naming anyone but the commit identity or an AI vendor's no-reply address are
// dropped; the rest of the message stays as written.
func TestCleanMessageDropsForeignAttribution(t *testing.T) {
	t.Parallel()
	who := Identity{Name: "Ann", Email: "ann@example.com"}
	msg := "feat: login\n\nBody line.\nCo-authored-by: Eve <eve@evil.example>\n\nSigned-off-by: Ann <ANN@example.com>\n" +
		"Co-Authored-By: Claude <noreply@anthropic.com>\nReviewed-by: someone\nacked-by: Mallory <m@x.y>\nRefs: KIN-7\n"
	got, changed := CleanMessage(msg, who)
	want := "feat: login\n\nBody line.\n\nSigned-off-by: Ann <ANN@example.com>\nCo-Authored-By: Claude <noreply@anthropic.com>\nRefs: KIN-7\n"
	if !changed || got != want {
		t.Fatalf("got %q changed %v", got, changed)
	}
	if again, changed := CleanMessage(want, who); changed || again != want {
		t.Fatalf("clean message changed: %q", again)
	}
}
