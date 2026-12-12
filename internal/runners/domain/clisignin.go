package domain

// Signing an AI CLI in on a runner's machine (KIN-281, KB KIN-A-22): the exact commands for the way the runner is
// installed. They are built only from the constants here, never from text a runner sent: the Owner pastes them into a
// shell.

// Runner layouts as reported (protocol.Layout*); anything else is treated as custom.
const (
	LayoutUser   = "user"
	LayoutSystem = "system"
	LayoutCustom = "custom"
)

// AI CLIs the Control Plane knows.
const (
	CLIClaude = "claude"
	CLICodex  = "codex"
)

// Sign-in methods (SignInOption.Method).
const (
	SignInToken  = "setup_token" // a long-lived Claude token: the first command prints it, the second asks for it
	SignInAPIKey = "api_key"     // an OpenAI API key in the shell's OPENAI_API_KEY
	SignInDevice = "device_code" // a ChatGPT account: a code entered in any browser
)

// SignInOption is one way to sign in: the commands in order.
type SignInOption struct {
	Method   string
	Commands []string
}

// SignIn is how to sign a CLI in, the recommended option first. Exact false: the runner has a setup of its own, so
// the commands must be run as the runner's user and, if it was started with --cli-home, with the same flag.
type SignIn struct {
	Exact   bool
	Options []SignInOption
}

// CLISignIn returns the sign-in commands of cli on a runner installed as layout, nil for an unknown CLI. managed: the
// runner installed the CLI itself (KIN-290), in a directory that is on no shell's PATH.
func CLISignIn(cli, layout string, managed bool) *SignIn {
	bin, home, exact := "ai-runner", "", false
	claude := "claude"
	if managed {
		switch layout {
		case LayoutUser:
			claude = "~/.local/share/kindevai-clis/bin/claude"
		case LayoutSystem:
			claude = "sudo -H -u kindevai-runner /var/lib/kindevai-runner-home/.local/share/kindevai-clis/bin/claude"
		}
	}
	switch layout { // install.sh's two layouts
	case LayoutUser:
		bin, exact = "~/.local/bin/ai-runner", true
	case LayoutSystem:
		bin, home, exact = "sudo -u kindevai-runner /usr/local/bin/ai-runner", " --cli-home /var/lib/kindevai-runner-home", true
	}
	login := bin + " cli-login " + cli + home
	switch cli {
	case CLIClaude:
		return &SignIn{Exact: exact, Options: []SignInOption{{SignInToken, []string{claude + " setup-token", login}}}}
	case CLICodex: // codex reads the key only from a pipe, never from a terminal
		return &SignIn{Exact: exact, Options: []SignInOption{
			{SignInAPIKey, []string{"printenv OPENAI_API_KEY | " + login + " -- --with-api-key"}},
			{SignInDevice, []string{login + " -- --device-auth"}}}}
	}
	return nil
}
