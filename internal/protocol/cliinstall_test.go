package protocol

import (
	"encoding/json"
	"testing"
)

func TestCLIInstallTakesOnlyListedCLIs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in CLIInstall
		ok bool
	}{
		{CLIInstall{"r1", "claude"}, true},
		{CLIInstall{"r1", "codex"}, true},
		{CLIInstall{"r1", "gemini"}, false},
		{CLIInstall{"r1", "claude; rm -rf /"}, false},
		{CLIInstall{"r1", "../claude"}, false},
		{CLIInstall{"", "claude"}, false},
		{CLIInstall{"a b", "claude"}, false},
	} {
		if err := c.in.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	// The command carries an id and nothing a runner could be told to run or fetch.
	if raw, _ := json.Marshal(CLIInstall{"r1", "claude"}); string(raw) != `{"requestId":"r1","cli":"claude"}` {
		t.Fatalf("body %s", raw)
	}
}

func TestCLIInstallStateValidate(t *testing.T) {
	t.Parallel()
	base := CLIInstallState{RequestID: "r1", CLI: "claude", Phase: InstallDownloading, Percent: 40, Version: "2.1.332",
		At: "2026-12-12T10:00:00Z"}
	with := func(f func(*CLIInstallState)) CLIInstallState { s := base; f(&s); return s }
	for name, c := range map[string]struct {
		s  CLIInstallState
		ok bool
	}{
		"downloading":      {base, true},
		"installed":        {with(func(s *CLIInstallState) { s.Phase = InstallInstalled }), true},
		"installed, what?": {with(func(s *CLIInstallState) { s.Phase, s.Version = InstallInstalled, "" }), false},
		"failed":           {with(func(s *CLIInstallState) { s.Phase, s.Code = InstallFailed, InstallErrNoSpace }), true},
		"failed, no code":  {with(func(s *CLIInstallState) { s.Phase = InstallFailed }), false},
		"code while going": {with(func(s *CLIInstallState) { s.Code = InstallErrNoSpace }), false},
		"error text":       {with(func(s *CLIInstallState) { s.Phase, s.Code = InstallFailed, "open /home/me: denied" }), false},
		"unknown phase":    {with(func(s *CLIInstallState) { s.Phase = "dancing" }), false},
		"percent":          {with(func(s *CLIInstallState) { s.Percent = 101 }), false},
		"version text":     {with(func(s *CLIInstallState) { s.Version = "<b>" }), false},
		"time":             {with(func(s *CLIInstallState) { s.At = "now" }), false},
		"another CLI":      {with(func(s *CLIInstallState) { s.CLI = "gemini" }), false},
	} {
		if err := c.s.Validate(); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	st := CLIStatus{Layout: LayoutUser, CLIs: []CLIState{{Name: "claude", Installed: true, Managed: true, Login: LoginUnknown}},
		Install: &CLIInstallState{RequestID: "r1", CLI: "claude", Phase: InstallFailed, Code: "from_the_future", At: base.At}}
	n := st.Normalized()
	if err := n.Validate(); err != nil || n.Install.Code != InstallErrInternal || st.Install.Code != "from_the_future" {
		t.Fatalf("a newer runner's code: %+v, %v", n.Install, err)
	}
	st.CLIs[0].Installed = false
	if err := st.Normalized().Validate(); err == nil {
		t.Fatal("managed but not installed passed")
	}
}
