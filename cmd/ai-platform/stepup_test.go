package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// stepUpBotAPI is a Bot API stand-in: it records sendMessage and answers getUpdates with a press of the first
// callback button it was sent, by Telegram user presser.
type stepUpBotAPI struct {
	mu       sync.Mutex
	presser  int64
	sent     []map[string]any
	answered int
}

func (f *stepUpBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := io.ReadAll(r.Body)
	switch {
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		f.sent = append(f.sent, m)
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		if len(f.sent) == 0 || strings.Contains(r.URL.RawQuery, "offset=") {
			_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
			return
		}
		kb := f.sent[0]["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)
		data := kb[0].(map[string]any)["callback_data"].(string)
		res, _ := json.Marshal([]map[string]any{{"update_id": 7, "callback_query": map[string]any{
			"id": "cbq1", "from": map[string]any{"id": f.presser}, "data": data}}})
		_, _ = io.WriteString(w, `{"ok":true,"result":`+string(res)+`}`)
	case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
		f.answered++
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// AC (KIN-137): a Telegram step-up goes out through the outbox with Confirm/Deny buttons to the linked chat, the
// press comes back through getUpdates → inbox, and only then the session holds a single-use grant for the scope.
func TestStepUpTelegramRoundTrip(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		presser int64
		granted bool
	}{{"linked user confirms", 4242, true}, {"another Telegram user", 9999, false}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = inst.Close() })
			if _, err := inst.DB.ExecContext(ctx, "INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', '2026-12-07T10:00:00Z')"); err != nil {
				t.Fatal(err)
			}
			session := identity.Session{TokenHash: identity.HashSessionToken("tok"), UserID: "u1", CreatedAt: time.Now(), LastSeenAt: time.Now(), Via: identity.ViaPassword}
			if err := identitydb.NewSessionRepository(inst.DB).Create(ctx, session); err != nil {
				t.Fatal(err)
			}
			if err := identitydb.NewTelegramRepository(inst.DB).CreateIdentity(ctx, identity.TelegramIdentity{UserID: "u1", TelegramID: 4242, LinkedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			vault := botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}}
			if err := vault.SetBotToken(ctx, "123456:AAH-test-token", "u1"); err != nil {
				t.Fatal(err)
			}
			api := &stepUpBotAPI{presser: c.presser}
			srv := httptest.NewServer(api)
			t.Cleanup(srv.Close)

			logger := slog.New(slog.DiscardHandler)
			msg := newMessaging(inst, logger)
			audit := newAudit(inst, logger)
			lim := ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10}, time.Now)
			id := &identityModule{Hasher: password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 1}),
				Auth: &httpapi.AuthHandler{IPLimiter: lim, LoginLimiter: lim}}
			newAlerts(inst, msg, audit, identitydb.NewUserRepository(inst.DB), srv.URL, logger)
			m := newStepUp(inst, msg, audit, id, srv.URL, logger)

			ch, err := m.Service.StartTelegram(ctx, auth.Principal{UserID: "u1", Login: "owner", Owner: true}, session.TokenHash,
				"terminal:r1", "en", "10.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			if n, err := msg.Outbox.Poll(ctx); err != nil || n != 1 {
				t.Fatalf("outbox delivered %d, %v", n, err)
			}
			if len(api.sent) != 1 || api.sent[0]["chat_id"] != float64(4242) ||
				!strings.Contains(api.sent[0]["text"].(string), "open a terminal on machine r1") {
				t.Fatalf("sent = %v", api.sent)
			}
			if err := m.poller.PollOnce(ctx); err != nil {
				t.Fatal(err)
			}
			if n, err := msg.Inbox.Poll(ctx); err != nil || n != 1 {
				t.Fatalf("inbox processed %d, %v", n, err)
			}
			if api.answered != 1 {
				t.Fatalf("answered callbacks = %d", api.answered)
			}
			_, state, err := m.Service.Challenge(ctx, session.TokenHash, ch.ID)
			if err != nil {
				t.Fatal(err)
			}
			err = m.Service.Consume(ctx, session.TokenHash, "terminal:r1")
			if c.granted && (state != identity.ChallengeGranted || err != nil) {
				t.Fatalf("state %s, consume %v; want granted", state, err)
			}
			if !c.granted && (state != identity.ChallengePending || err == nil) {
				t.Fatalf("state %s, consume %v; want pending and no grant", state, err)
			}
		})
	}
}
