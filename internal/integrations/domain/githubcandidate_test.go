package domain

import "testing"

func TestConsentCovers(t *testing.T) {
	t.Parallel()
	agreed := func(why AccessLoss, missing ...string) Consent {
		return Consent{Losses: []AcceptedLoss{{FullName: "acme/api", Reason: why, Missing: missing}}}
	}
	for name, c := range map[string]struct {
		consent Consent
		why     AccessLoss
		missing []string
		want    bool
	}{
		"the same":                    {agreed(LossRunners), LossRunners, nil, true},
		"everything covers a part":    {agreed(LossNotInstalled), LossPermission, []string{"contents"}, true},
		"a part not everything":       {agreed(LossPermission, "checks"), LossNotInstalled, nil, false},
		"fewer permissions":           {agreed(LossPermission, "checks", "contents"), LossPermission, []string{"contents"}, true},
		"another permission":          {agreed(LossPermission, "checks"), LossPermission, []string{"checks", "contents"}, false},
		"runners were named":          {agreed(LossPermission, "checks", AdministrationPermission), LossRunners, nil, true},
		"runners were not named":      {agreed(LossPermission, "checks"), LossRunners, nil, false},
		"not confirmed is no consent": {agreed(LossUnchecked), LossNotInstalled, nil, false},
	} {
		if got := c.consent.Covers("Acme/API", c.why, c.missing); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
		if c.consent.Covers("acme/other", c.why, c.missing) {
			t.Errorf("%s: covers another repository", name)
		}
	}
}
