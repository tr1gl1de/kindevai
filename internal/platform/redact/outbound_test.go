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
