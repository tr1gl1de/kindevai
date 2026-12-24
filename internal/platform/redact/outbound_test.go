package redact

import "testing"

// KIN-635: what Outbound returns is left alone by Credentials (the outbox's own check) and keeps its lines.
func TestOutboundPassesTheOutboxCheckAndKeepsLines(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ in, want string }{
		"prose is untouched":  {"Reset password: steps below\n  - one", "Reset password: steps below\n  - one"},
		"a parameter":         {"Remove token=abc from the URL", "Remove token=[redacted] from the URL"},
		"lines and indents":   {"Task done\n  Fix password=hunter2 \r\n\nAlpha", "Task done\n  Fix password=[redacted] \r\n\nAlpha"},
		"a token prefix":      {"Rotate ghp_abcDEF123456 in CI", "Rotate [redacted] in CI"},
		"a scheme over lines": {"Header: Bearer\nabc123XYZ789", "Header: Bearer [redacted]"},
		"a private key":       {"key:\n-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----\nend", "key:\n[redacted]\nend"},
	} {
		got := Outbound(c.in)
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if Credentials(got) != got {
			t.Errorf("%s: Credentials still changes %q", name, got)
		}
	}
}

// KIN-635: documentation that only stands for a value (a placeholder, a comparison) is left as written, and the
// markdown around a real value survives its masking.
func TestOutboundKeepsPlaceholdersAndMarkdown(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"Open `?token={token}` in the browser",
		"Set `client_secret=$CLIENT_SECRET` first",
		"export API_KEY=${API_KEY}",
		"if token==nil {\n\treturn\n}",
		"Pass `token=<token>`.",
		`run with token="$TOKEN"`,
		"the `token=` parameter",
		"Send password: {password}",
	} {
		if got := Outbound(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	for in, want := range map[string]string{
		"Open `?token=abc123` now":        "Open `?token=[redacted]` now",
		"Set `password=hunter2`.":         "Set `password=[redacted]`.",
		"export API_KEY=abc123":           "export API_KEY=[redacted]",
		"token==abc123":                   "token=[redacted]",
		"password=$uper$ecret":            "password=[redacted]",
		"token={ghp_abcDEF123456}":        "token=[redacted]",
		"token=<perm:abcDEF123456>":       "token=[redacted]",
		"client_secret={x}hunter2 is bad": "client_secret=[redacted] is bad",
		`use token="abc123"`:              `use token=[redacted]`,
	} {
		got := Outbound(in)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if Credentials(got) != got {
			t.Errorf("%q: Credentials still changes %q", in, got)
		}
	}
}
