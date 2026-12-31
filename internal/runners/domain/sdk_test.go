package domain_test

import (
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

func TestCapabilitiesWithSDK(t *testing.T) {
	t.Parallel()
	base, err := domain.NewCapabilities("linux", "amd64", false, false, []domain.Tool{{Name: "go", Version: "go1.24.0"}, {Name: "git"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c, err := base.WithSDK(map[string]string{"go": domain.ToolOriginFound}, []string{"npm", "node"})
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := c.Tool("go"); g.Origin != domain.ToolOriginFound {
		t.Fatalf("go origin %q", g.Origin)
	}
	if g, _ := c.Tool("git"); g.Origin != "" {
		t.Fatalf("git origin %q", g.Origin)
	}
	if !slices.Equal(c.Installable, []string{"node", "npm"}) {
		t.Fatalf("installable %v", c.Installable)
	}
	if g, _ := base.Tool("go"); g.Origin != "" {
		t.Fatal("WithSDK changed the report it was called on")
	}
	for name, tc := range map[string]struct {
		origins     map[string]string
		installable []string
	}{
		"an unknown origin":            {map[string]string{"go": "https://evil.example/go"}, nil},
		"an origin of a tool it lacks": {map[string]string{"node": domain.ToolOriginPath}, nil},
		"installable it already has":   {nil, []string{"go"}},
		"installable listed twice":     {nil, []string{"node", "node"}},
		"installable that is no name":  {nil, []string{"curl | sh"}},
		"too many installable":         {nil, make([]string, domain.MaxTools+1)},
	} {
		if _, err := base.WithSDK(tc.origins, tc.installable); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
