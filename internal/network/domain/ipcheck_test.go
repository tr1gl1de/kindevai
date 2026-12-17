package domain_test

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/network/domain"
)

func TestExpectedIPs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		v4   bool
		want string
		code string
	}{
		{"203.0.113.7", true, "203.0.113.7", ""},
		{" 203.0.113.7, 198.51.100.9/24\n203.0.113.7", true, "203.0.113.7,198.51.100.0/24", ""},
		{"", true, "", ""},
		{"2001:db8:1:2:3::4/64", false, "2001:db8:1:2::/64", ""},
		{"198.51.0.0/16", true, "", "ip_range_too_wide"},
		{"0.0.0.0/0", true, "", "ip_not_public"},
		{"2001:db8::/32", false, "", "ip_range_too_wide"},
		{"10.0.0.0/24", true, "", "ip_not_public"},
		{"2001:db8::/64", true, "", "ip_family"},
		{"203.0.113.7/33", true, "", "ip_format"},
		{"1.1.1.1,1.1.1.2,1.1.1.3,1.1.1.4,1.1.1.5,1.1.1.6,1.1.1.7,1.1.1.8,1.1.1.9", true, "", "ip_too_many"},
	} {
		got, err := domain.ExpectedIPs("f", c.in, c.v4)
		if got != c.want || code(err) != c.code {
			t.Errorf("ExpectedIPs(%q) = %q, %v; want %q, %q", c.in, got, err, c.want, c.code)
		}
	}
}

func TestIPVerdictWithAListAndARange(t *testing.T) {
	t.Parallel()
	exp := domain.Expected{IPv4: "203.0.113.7,198.51.100.0/24"}
	for ip, want := range map[string]string{"203.0.113.7": "", "198.51.100.77": "", "192.0.2.1": domain.CodeIPMismatch, "": domain.CodeIPUnverified} {
		if got := domain.IPVerdict(exp, ip, ""); got != want {
			t.Errorf("%q: %q, want %q", ip, got, want)
		}
	}
}

// AC 7: the runner's address replaces the installation's; a project or CLI profile only adds a condition.
func TestResolveRequiresTheRunnersAddressUnderAnyProject(t *testing.T) {
	t.Parallel()
	ip := func(name, v4 string) *domain.Profile {
		p := profile(t, domain.ProfileInput{Name: name, ExpectedIPv4: v4})
		return &p
	}
	layers := []domain.Layer{{Level: domain.LevelSystem, Profile: ip("sys", "203.0.113.1")},
		{Level: domain.LevelRunner, Profile: ip("run", "203.0.113.2")}}
	if e := domain.Resolve(layers); !slices.Equal(e.RequireIPv4, []string{"203.0.113.2"}) {
		t.Fatalf("runner level: %v", e.RequireIPv4)
	}
	e := domain.Resolve(append(layers, domain.Layer{Level: domain.LevelProject, Profile: ip("prj", "198.51.100.1")},
		domain.Layer{Level: domain.LevelRole, Profile: ip("cli", "")}))
	if !slices.Equal(e.RequireIPv4, []string{"203.0.113.2", "198.51.100.1"}) {
		t.Fatalf("project level replaced the runner's address: %v", e.RequireIPv4)
	}
	strict := profile(t, domain.ProfileInput{Name: "s", Enforcement: domain.EnforcementStrict, ExpectedIPv4: "203.0.113.9",
		Proxy: proxy(t, "http://proxy.example:3128")})
	if e := domain.Resolve([]domain.Layer{{Level: domain.LevelSystem, Profile: &strict}}); e.RequireIPv4 != nil || e.ExpectedIPv4 != "203.0.113.9" {
		t.Fatalf("strict compares the proxy's address only: %+v", e)
	}
}

func TestCheckModeStepUp(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from, to domain.CheckMode
		want     bool
	}{
		{domain.CheckUndecided, domain.CheckSkip, true},
		{domain.CheckOn, domain.CheckSkip, true},
		{domain.CheckLegacy, domain.CheckSkip, true},
		{domain.CheckSkip, domain.CheckUndecided, true},
		{domain.CheckSkip, domain.CheckOn, true},
		{domain.CheckUndecided, domain.CheckOn, false},
		{domain.CheckLegacy, domain.CheckOn, false},
		{domain.CheckSkip, domain.CheckSkip, false},
	} {
		if got := domain.NeedsStepUp(c.from, c.to); got != c.want {
			t.Errorf("%s → %s: %v", c.from, c.to, got)
		}
	}
	if _, err := domain.NewCheckMode("legacy"); code(err) != "check_mode" {
		t.Fatalf("legacy can be chosen: %v", err)
	}
	if got := domain.ConfirmableIPv6("2001:db8:1:2:aaaa::1"); got != "2001:db8:1:2::/64" {
		t.Fatalf("ConfirmableIPv6 = %q", got)
	}
}

// KIN-513: the IPv4 match is optional and OFF unless the Owner turned it on; no decision at all is not an error.
func TestIPv4CheckIsOffUnlessTheOwnerTurnedItOn(t *testing.T) {
	t.Parallel()
	for m, off := range map[domain.CheckMode]bool{domain.CheckUndecided: true, domain.CheckSkip: true, domain.CheckLegacy: true, domain.CheckOn: false, domain.CheckMode("garbage"): false} {
		if m.Skips() != off {
			t.Errorf("%s.Skips() = %v, want %v", m, m.Skips(), off)
		}
	}
}
