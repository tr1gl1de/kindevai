package messaging

import (
	"encoding/json"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// KIN-635: a text masked for sending passes the outbox's secret check, placeholders included, while the same values
// unmasked are still refused.
func TestOutboxAcceptsOutboundTextAndRefusesSecrets(t *testing.T) {
	t.Parallel()
	payload := func(s string) []byte {
		b, err := json.Marshal(map[string]string{"content": s})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, s := range []string{"`?token={token}`", "`client_secret=$CLIENT_SECRET`", "export API_KEY=${API_KEY}",
		"token==nil", "`?token=abc123`", "password=hunter2", "token={ghp_abcDEF123456}"} {
		if _, err := outboxPayload(payload(redact.Outbound(s))); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"token=abc123", "`client_secret=abc123`", "token={ghp_abcDEF123456}"} {
		if _, err := outboxPayload(payload(s)); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}
