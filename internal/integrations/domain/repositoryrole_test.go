package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRepositoryRoleAndDescription(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r, err := NewRepository("r1", "p1", "acme", "api", "", now)
	if err != nil || r.Role != "" || r.Description() != "" || r.Main {
		t.Fatalf("new: %+v %v", r, err)
	}
	var ve *ValidationError
	if err := r.SetRole("boss", now); !errors.As(err, &ve) || ve.Code != "repository_role" {
		t.Fatalf("role: %v", err)
	}
	for _, role := range append([]RepositoryRole{""}, RepositoryRoles...) {
		if err := r.SetRole(string(role), now); err != nil || r.Role != role {
			t.Fatalf("role %q: %v", role, err)
		}
	}
	for name, bad := range map[string]string{"long": strings.Repeat("я", MaxRepositoryDescription+1), "two lines": "a\nb", "line separator": "a" + string(rune(0x2028)) + "b", "not utf-8": "a\xff"} {
		if err := r.SetDescription(bad, now); !errors.As(err, &ve) || ve.Code != "repository_description" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := r.SetDescription(strings.Repeat("я", MaxRepositoryDescription), now); err != nil {
		t.Fatal(err)
	}
}

// GitHub's description is shown until the Owner writes another, and follows GitHub while it is the one in use.
func TestRepositoryDescriptionFollowsGitHub(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r, _ := NewRepository("r1", "p1", "acme", "api", "", now)
	read := func(text string) {
		r.StartSync("s", now)
		r.FinishSync("s", SyncResult{CheckResult: CheckResult{OK: true}, State: RepoState{Description: text}}, now)
	}
	read("Orders\nand\tpayments " + strings.Repeat("я", 2000))
	if d := r.Description(); !strings.HasPrefix(d, "Orders and payments я") || utf8.RuneCountInString(d) != MaxRepositoryDescription {
		t.Fatalf("GitHub's text as %d bytes: %.40q", len(d), d)
	}
	read("Orders")
	_ = r.SetDescription("Orders", now) // what the form was filled with
	read("Orders and payments")
	if r.Description() != "Orders and payments" {
		t.Fatalf("does not follow: %q", r.Description())
	}
	_ = r.SetDescription("The main API", now)
	read("Something else")
	if r.Description() != "The main API" {
		t.Fatalf("the Owner's text was replaced: %q", r.Description())
	}
	_ = r.SetDescription("Pay"+string(rune(0x202e))+"ments", now)
	if r.Description() != "Payments" {
		t.Fatalf("hidden characters kept: %q", r.Description())
	}
	_ = r.SetDescription("", now)
	if r.Description() != "" {
		t.Fatalf("not cleared: %q", r.Description())
	}
}
