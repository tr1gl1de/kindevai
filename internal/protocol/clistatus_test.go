package protocol

import (
	"strings"
	"testing"
)

func TestCLIStatusValidate(t *testing.T) {
	t.Parallel()
	ok := func() CLIStatus {
		return CLIStatus{Layout: LayoutUser, CLIs: []CLIState{{Name: "claude", Installed: true, Version: "2.1.346 (Claude Code)",
			Login: LoginSignedIn}, {Name: "codex", Login: LoginUnknown}}}
	}
	if err := ok().Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (CLIStatus{Layout: LayoutCustom}).Validate(); err != nil {
		t.Fatalf("no CLIs: %v", err)
	}
	bad := map[string]func(*CLIStatus){
		"layout":                func(s *CLIStatus) { s.Layout = "/home/someone" },
		"name":                  func(s *CLIStatus) { s.CLIs[0].Name = "claude; rm -rf" },
		"duplicate":             func(s *CLIStatus) { s.CLIs[1].Name = "claude" },
		"login":                 func(s *CLIStatus) { s.CLIs[0].Login = "someone@example.com" },
		"long version":          func(s *CLIStatus) { s.CLIs[0].Version = strings.Repeat("1", MaxCLIVersionLen+1) },
		"control in version":    func(s *CLIStatus) { s.CLIs[0].Version = "1\x1b[31m" },
		"missing but signed in": func(s *CLIStatus) { s.CLIs[1].Login = LoginSignedIn },
		"missing with version":  func(s *CLIStatus) { s.CLIs[1].Version = "1.0.0" },
		"on and off the PATH":   func(s *CLIStatus) { s.CLIs[0].OutsidePath = true },
		"too many":              func(s *CLIStatus) { s.CLIs = make([]CLIState, MaxCLIStates+1) },
	}
	for name, breakIt := range bad {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := ok()
			breakIt(&s)
			if s.Validate() == nil {
				t.Fatalf("accepted %+v", s)
			}
		})
	}
}
