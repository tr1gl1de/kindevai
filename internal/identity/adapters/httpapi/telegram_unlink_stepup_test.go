package httpapi

import (
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

// KIN-452 AC: unlinking Telegram removes a sign-in method, the Telegram confirmations and the alerts sent there, so it
// needs a dangerous step-up (telegram:unlink): without one Telegram stays linked, with one it is unlinked. Nothing
// linked is refused before any prompt.
func TestTelegramUnlinkNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	web := e.link(t, "alice", 42, "Ann")
	unlink := call{method: "DELETE", target: "/api/telegram/link", cookie: web}
	rec := doCall(t, e.h, unlink)
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	if got := decode(t, rec)["scope"]; got != TelegramUnlinkScope {
		t.Fatalf("scope = %v", got)
	}
	stepuptest.Covers(t, "DELETE /api/telegram/link", "telegram:unlink")
	if countRows(t, e.db, "SELECT count(*) FROM telegram_identities WHERE user_id = 'u-alice'") != 1 {
		t.Fatal("Telegram unlinked without a step-up")
	}
	stepUpWith(t, e.h, web, TelegramUnlinkScope)
	if rec := doCall(t, e.h, unlink); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink with a step-up = %d %s", rec.Code, rec.Body)
	}
	wantError(t, doCall(t, e.h, unlink), http.StatusUnauthorized, "telegram_not_linked")
}
