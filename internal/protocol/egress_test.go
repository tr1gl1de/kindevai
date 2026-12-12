package protocol

import "testing"

func TestEgressVerdict(t *testing.T) {
	t.Parallel()
	one := NetworkProfile{RequireIPv4: []string{"203.0.113.7"}}
	list := NetworkProfile{RequireIPv4: []string{"203.0.113.7,198.51.100.0/24"}}
	both := NetworkProfile{RequireIPv4: []string{"203.0.113.7"}, RequireIPv6: []string{"2001:db8:1:2::/64"}}
	project := NetworkProfile{RequireIPv4: []string{"203.0.113.0/24", "203.0.113.9"}}
	for name, c := range map[string]struct {
		p    NetworkProfile
		r    EgressRoute
		want string
	}{
		"match":                       {one, EgressRoute{IPv4: "203.0.113.7"}, ""},
		"another address":             {one, EgressRoute{IPv4: "203.0.113.8"}, EgressIPMismatch},
		"unknown address":             {one, EgressRoute{Code: "timeout"}, EgressIPUnverified},
		"nothing required":            {NetworkProfile{}, EgressRoute{IPv4: "203.0.113.7"}, EgressIPNotSet},
		"in the range":                {list, EgressRoute{IPv4: "198.51.100.200"}, ""},
		"outside list":                {list, EgressRoute{IPv4: "198.51.101.1"}, EgressIPMismatch},
		"IPv6 not confirmed":          {one, EgressRoute{IPv4: "203.0.113.7", IPv6: "2001:db8::1"}, EgressIPv6Open},
		"IPv6 open, address unknown":  {both, EgressRoute{IPv4: "203.0.113.7", IPv6Open: true}, EgressIPv6Open},
		"IPv6 confirmed":              {both, EgressRoute{IPv4: "203.0.113.7", IPv6: "2001:db8:1:2::abcd"}, ""},
		"IPv6 from another network":   {both, EgressRoute{IPv4: "203.0.113.7", IPv6: "2001:db8:9::1"}, EgressIPv6Open},
		"confirmed IPv6 not in use":   {both, EgressRoute{IPv4: "203.0.113.7"}, ""},
		"project demands another one": {project, EgressRoute{IPv4: "203.0.113.7"}, EgressIPMismatch},
		"runner and project agree":    {project, EgressRoute{IPv4: "203.0.113.9"}, ""},
	} {
		if got := EgressVerdict(c.p, c.r); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestEgressStatusValidate(t *testing.T) {
	t.Parallel()
	ok := EgressStatus{Check: IPCheckOn, Routes: []EgressRoute{{CLIs: []string{"claude", "codex"}, IPv4: "203.0.113.7", IPv6: "2001:db8::1"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]EgressRoute{
		"no cli":        {IPv4: "203.0.113.7"},
		"cli name":      {CLIs: []string{"Bad Name"}},
		"not an IPv4":   {CLIs: []string{"claude"}, IPv4: "2001:db8::1"},
		"markup":        {CLIs: []string{"claude"}, IPv4: "<b>"},
		"IPv4 as IPv6":  {CLIs: []string{"claude"}, IPv6: "::ffff:203.0.113.7"},
		"code":          {CLIs: []string{"claude"}, Code: "a b"},
		"zoned address": {CLIs: []string{"claude"}, IPv6: "fe80::1%eth0"},
	} {
		if (EgressStatus{Check: IPCheckOn, Routes: []EgressRoute{r}}).Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if (EgressStatus{Routes: make([]EgressRoute, MaxEgressRoutes+1)}).Validate() == nil {
		t.Error("too many routes accepted")
	}
}
