package domain

import "testing"

func TestSuspensionsHold(t *testing.T) {
	t.Parallel()
	s := Suspensions{{InstallationID: 7, Account: "Acme"}}
	for name, c := range map[string]struct {
		repo Repository
		want bool
	}{
		"its installation":                  {Repository{InstallationID: 7, FullName: "renamed/api"}, true},
		"its account, installation unknown": {Repository{FullName: "acme/api"}, true},
		"its account, reinstalled":          {Repository{InstallationID: 3, FullName: "ACME/api"}, true},
		"another account":                   {Repository{InstallationID: 8, FullName: "acme-labs/api"}, false},
	} {
		if got := s.Holds(c.repo); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
