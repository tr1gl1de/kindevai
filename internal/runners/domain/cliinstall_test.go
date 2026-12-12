package domain

import (
	"strings"
	"testing"
	"time"
)

func TestCLIInstallCommand(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		cli, layout string
		installer   bool
		want        string
		exact       bool
	}{
		{CLIClaude, LayoutUser, true, "~/.local/bin/ai-runner cli-install claude", true},
		{CLICodex, LayoutSystem, true, "sudo -u kindevai-runner /usr/local/bin/ai-runner cli-install codex --cli-home /var/lib/kindevai-runner-home --data-dir /var/lib/kindevai-runner", true},
		{CLICodex, LayoutCustom, true, "ai-runner cli-install codex", false},
		{CLIClaude, LayoutUser, false, "npm install -g @anthropic-ai/claude-code", false},
		{CLICodex, "", false, "npm install -g @openai/codex", false},
	} {
		if m := CLIInstallCommand(c.cli, c.layout, c.installer); m == nil || m.Command != c.want || m.Exact != c.exact {
			t.Errorf("%+v: %+v", c, m)
		}
	}
	if m := CLIInstallCommand("gemini; id", LayoutUser, true); m != nil {
		t.Fatalf("an unknown CLI: %+v", m)
	}
}

// The panel's own copy is not on anyone's PATH, so its sign-in command names it.
func TestSignInOfAManagedClaude(t *testing.T) {
	t.Parallel()
	for layout, want := range map[string]string{
		LayoutUser:   "~/.local/share/kindevai-clis/bin/claude setup-token",
		LayoutSystem: "sudo -H -u kindevai-runner /var/lib/kindevai-runner-home/.local/share/kindevai-clis/bin/claude setup-token",
		LayoutCustom: "claude setup-token",
	} {
		s := CLISignIn(CLIClaude, layout, true)
		if got := s.Options[0].Commands; got[0] != want || !strings.Contains(got[1], "cli-login claude") {
			t.Errorf("%s: %v", layout, got)
		}
	}
	if s := CLISignIn(CLIClaude, LayoutUser, false); s.Options[0].Commands[0] != "claude setup-token" {
		t.Errorf("the owner's own: %v", s.Options[0].Commands)
	}
}

func TestCLIInstallPending(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	i := CLIInstall{RequestedAt: at}
	if !i.Pending(at.Add(CLIInstallWindow-time.Second)) || i.Pending(at.Add(CLIInstallWindow)) {
		t.Error("window")
	}
	if i.FinishedAt = &at; i.Pending(at) {
		t.Error("finished")
	}
}
