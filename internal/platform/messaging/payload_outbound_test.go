package messaging

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// KIN-635: a text masked for sending passes the outbox's secret check, placeholders included, while the same values
// unmasked are still refused.
func TestOutboxAcceptsOutboundTextAndRefusesSecrets(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"`?token={token}`", "`client_secret=$CLIENT_SECRET`", "export API_KEY=${API_KEY}",
		"token==nil", "`?token=abc123`", "password=hunter2", "token={ghp_abcDEF123456}"} {
		if _, err := outboxPayload(contentPayload(t, redact.Outbound(s))); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"token=abc123", "`client_secret=abc123`", "token={ghp_abcDEF123456}", "password=<hunter2>",
		"token={s3cr3t}", "client_secret=<Winter2026>", "secret:{s3cr3t}", "PASSWORD=$HUNTER2", "--token=${s3cr3tvalue}",
		"password={correct-horse-battery-staple}", "token={deadbeefdeadbeefdeadbeefdeadbeefdeadbeef}",
		"api_key={AbCdEf123456GhIjKl78}"} {
		if _, err := outboxPayload(contentPayload(t, redact.Outbound(s))); err != nil {
			t.Errorf("masked %q: %v", s, err)
		}
		if _, err := outboxPayload(contentPayload(t, s)); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

// KIN-635: what comes in is cleaned strictly, placeholders included.
func TestInboxStaysStrictAboutPlaceholders(t *testing.T) {
	t.Parallel()
	got, err := inboxPayload(contentPayload(t, "export API_KEY=${API_KEY}"))
	if err != nil || !strings.Contains(string(got), "API_KEY=[redacted]") {
		t.Fatalf("%s %v", got, err)
	}
}

// KIN-635: whatever the text, the outbox accepts what Outbound made of it, and masking it again changes nothing.
func FuzzOutboundPassesTheOutboxCheck(f *testing.F) {
	for _, s := range []string{"`?token={token}`", "token={token}`, password=<hunter2>", "Bearer\nabc123XYZ789",
		"password=\n$TOKEN", `"token": "abc" token="<token>"`, "a `secret=abc`.) b", "token==nil}`", "password:`x",
		"-----BEGIN RSA PRIVATE KEY-----\ntoken=`", "Authorization:Bearer ${TOKEN}", "  key=v \r\n\ttoken: {token}"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			t.Skip("JSON would replace the bytes")
		}
		out := redact.Outbound(s)
		if _, err := outboxPayload(contentPayload(t, out)); err != nil {
			t.Fatalf("%q -> %q: %v", s, out, err)
		}
		if again := redact.Outbound(out); again != out {
			t.Fatalf("%q -> %q -> %q", s, out, again)
		}
	})
}

func contentPayload(t *testing.T, s string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{"content": s})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
