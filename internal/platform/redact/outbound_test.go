package redact

import (
	"strings"
	"testing"
)

// KIN-635: what Outbound returns is left alone by OutboundCredentials (the outbox's own check) and keeps its lines.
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
		if OutboundCredentials(got) != got {
			t.Errorf("%s: OutboundCredentials still changes %q", name, got)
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
		if OutboundCredentials(got) != got {
			t.Errorf("%q: OutboundCredentials still changes %q", in, got)
		}
	}
}

// KIN-635: braces, angle brackets or a dollar sign around a value do not make it a placeholder — only a name that
// itself names a credential does, and only on the way out: Text and Credentials mask them all.
func TestWrappedValuesAreStillMasked(t *testing.T) {
	t.Parallel()
	for in, value := range map[string]string{
		"password=<hunter2>":                                   "hunter2",
		"token={s3cr3t}":                                       "s3cr3t",
		"client_secret=<Winter2026>":                           "Winter2026",
		"password:<hunter2>":                                   "hunter2",
		"secret:{s3cr3t}":                                      "s3cr3t",
		"API_KEY=$ABC123DEF":                                   "ABC123DEF",
		"PASSWORD=$HUNTER2":                                    "HUNTER2",
		"password={correct-horse-battery-staple}":              "horse",
		"--token=${s3cr3tvalue}":                               "s3cr3tvalue",
		"token={a3f5c9d1e7b24f8a9c0d1e2f3a4b5c6d}":             "a3f5c9d1",
		"token={deadbeefdeadbeefdeadbeefdeadbeefdeadbeef}":     "deadbeef",
		"api_key={AbCdEf123456GhIjKl78}":                       "AbCdEf123456",
		"password=!!!!":                                        "!!!!",
		"password=abc`":                                        "abc",
		"token==abc123":                                        "abc123",
		"token={ghp_abcDEF123456}":                             "ghp_",
		"password={aB3dE5fG7hJ9kL1mN3pQ5rS7tU9vW1xY3password}": "aB3dE5",
	} {
		for name, redactor := range map[string]func(string) string{"Text": Text, "Credentials": Credentials,
			"OutboundCredentials": OutboundCredentials, "Outbound": Outbound} {
			if got := redactor(in); strings.Contains(got, value) {
				t.Errorf("%s(%q) = %q", name, in, got)
			}
		}
	}
}

// KIN-635: a placeholder names the credential it stands for.
func TestPlaceholdersNamingACredentialPassOnTheWayOut(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"token={token}", "client_secret=$CLIENT_SECRET", "api_key=${API_KEY}",
		"token=<your-token>", "password:<password>", "secret: {client_secret}"} {
		if got := Outbound(s); got != s {
			t.Errorf("Outbound(%q) = %q", s, got)
		}
		if got := OutboundCredentials(s); got != s {
			t.Errorf("OutboundCredentials(%q) = %q", s, got)
		}
	}
}

// KIN-635: the placeholders and the markdown tail are for documentation only; Credentials, which cleans what comes in,
// masks as it did before.
func TestCredentialsStaysStrict(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"export API_KEY=${API_KEY}":    "export API_KEY=[redacted]",
		"token={token}":                "token=[redacted]",
		"Open `?token={token}` now":    "Open `?token=[redacted] now",
		"Open `?token=abc123` now":     "Open `?token=[redacted] now",
		"if token==nil {":              "if token=[redacted] {",
		"the `token=` parameter":       "the `token=[redacted] parameter",
		"client_secret=$CLIENT_SECRET": "client_secret=[redacted]",
	} {
		if got := Credentials(in); got != want {
			t.Errorf("Credentials(%q) = %q, want %q", in, got, want)
		}
	}
}
