package domain

import (
	"reflect"
	"testing"
)

func TestCLISignIn(t *testing.T) {
	t.Parallel()
	const (
		user = "~/.local/bin/ai-runner cli-login "
		sys  = "sudo -u kindevai-runner /usr/local/bin/ai-runner cli-login "
		home = " --cli-home /var/lib/kindevai-runner-home"
	)
	cases := map[string]struct {
		cli, layout string
		want        *SignIn
	}{
		"claude, user install": {"claude", LayoutUser, &SignIn{Exact: true, Options: []SignInOption{
			{Method: SignInToken, Commands: []string{"claude setup-token", user + "claude"}}}}},
		"codex, user install": {"codex", LayoutUser, &SignIn{Exact: true, Options: []SignInOption{
			{Method: SignInAPIKey, Commands: []string{"printenv OPENAI_API_KEY | " + user + "codex -- --with-api-key"}},
			{Method: SignInDevice, Commands: []string{user + "codex -- --device-auth"}}}}},
		"claude, system service": {"claude", LayoutSystem, &SignIn{Exact: true, Options: []SignInOption{
			{Method: SignInToken, Commands: []string{"claude setup-token", sys + "claude" + home}}}}},
		"codex, system service": {"codex", LayoutSystem, &SignIn{Exact: true, Options: []SignInOption{
			{Method: SignInAPIKey, Commands: []string{"printenv OPENAI_API_KEY | " + sys + "codex" + home + " -- --with-api-key"}},
			{Method: SignInDevice, Commands: []string{sys + "codex" + home + " -- --device-auth"}}}}},
		"claude, own setup": {"claude", LayoutCustom, &SignIn{Options: []SignInOption{
			{Method: SignInToken, Commands: []string{"claude setup-token", "ai-runner cli-login claude"}}}}},
		"claude, old runner": {"claude", "", &SignIn{Options: []SignInOption{
			{Method: SignInToken, Commands: []string{"claude setup-token", "ai-runner cli-login claude"}}}}},
		"a CLI this Control Plane does not know": {"gemini", LayoutUser, nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := CLISignIn(c.cli, c.layout, false); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}
