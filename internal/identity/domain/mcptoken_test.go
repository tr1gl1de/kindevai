package domain_test

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestNewMCPTokenKeepsOnlyTheHash(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	value, tok, err := domain.NewMCPToken(rand.Reader, domain.MCPTokenSpec{Name: " laptop ", Mode: domain.MCPRead, AllProjects: true}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(value, "kmcp_") || len(value) != 5+43 || !domain.LooksLikeMCPToken(value) {
		t.Fatalf("value %q", value)
	}
	if string(tok.Hash) != string(domain.HashMCPToken(value)) || strings.Contains(string(tok.Hash), value) {
		t.Fatal("hash")
	}
	if tok.Hint != value[len(value)-4:] || tok.Name != "laptop" || tok.ID == "" || tok.ID == value {
		t.Fatalf("token %+v", tok)
	}
	if tok.ExpiresAt == nil || !tok.ExpiresAt.Equal(now.Add(90*24*time.Hour)) { // limited by default
		t.Fatalf("expiry %v", tok.ExpiresAt)
	}
	if tok.Expired(now.Add(89*24*time.Hour)) || !tok.Expired(now.Add(90*24*time.Hour)) {
		t.Fatal("expiry boundary")
	}
}

func TestMCPTokenSpecValidation(t *testing.T) {
	t.Parallel()
	days := func(n int) *int { return &n }
	ok := domain.MCPTokenSpec{Name: "a", Mode: domain.MCPAct, AllProjects: true}
	for name, c := range map[string]struct {
		change      func(*domain.MCPTokenSpec)
		field, code string
	}{
		"empty name":      {func(s *domain.MCPTokenSpec) { s.Name = "  " }, "name", "required"},
		"long name":       {func(s *domain.MCPTokenSpec) { s.Name = strings.Repeat("я", 65) }, "name", "too_long"},
		"control in name": {func(s *domain.MCPTokenSpec) { s.Name = "a\nb" }, "name", "invalid"},
		"no mode":         {func(s *domain.MCPTokenSpec) { s.Mode = "" }, "mode", "invalid"},
		"no projects":     {func(s *domain.MCPTokenSpec) { s.AllProjects = false }, "projectIds", "required"},
		"all and some":    {func(s *domain.MCPTokenSpec) { s.ProjectIDs = []string{"p"} }, "projectIds", "invalid"},
		"too many": {func(s *domain.MCPTokenSpec) {
			s.AllProjects = false
			for i := range 51 {
				s.ProjectIDs = append(s.ProjectIDs, strings.Repeat("p", i+1))
			}
		}, "projectIds", "out_of_range"},
		"negative days": {func(s *domain.MCPTokenSpec) { s.ExpiresInDays = days(-1) }, "expiresInDays", "out_of_range"},
		"too many days": {func(s *domain.MCPTokenSpec) { s.ExpiresInDays = days(366) }, "expiresInDays", "out_of_range"},
	} {
		spec := ok
		c.change(&spec)
		_, _, err := domain.NewMCPToken(rand.Reader, spec, "u1", time.Now())
		var ve *domain.ValidationError
		if !errors.As(err, &ve) || ve.Field != c.field || ve.Code != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	spec := ok
	spec.ExpiresInDays = days(0)
	if _, tok, err := domain.NewMCPToken(rand.Reader, spec, "u1", time.Now()); err != nil || tok.ExpiresAt != nil {
		t.Fatalf("never expires: %v %v", tok.ExpiresAt, err)
	}
}

func TestLooksLikeMCPTokenRefusesOtherShapes(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"", "kmcp_", "Bearer x", "kmcp_" + strings.Repeat("a", 42), "kmcp_" + strings.Repeat("a", 44), "kmcp_" + strings.Repeat("!", 43)} {
		if domain.LooksLikeMCPToken(v) {
			t.Errorf("%q accepted", v)
		}
	}
}
