package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// KIN-441 AC: creating an account, disabling, enabling it and resetting its password need a fresh, single-use
// step-up. Without one the Owner gets 403 step_up_required with the scope and the dangerous tier, and nothing changes.
func TestAccountChangesNeedStepUp(t *testing.T) {
	t.Parallel()
	h := accountsStack(t)
	owner, _ := login(t, h, "owner", "correct horse battery")
	refused := func(c call, scope string) {
		t.Helper()
		c.cookie = owner
		rec := doCall(t, h, c)
		b := decode(t, rec)
		if rec.Code != http.StatusForbidden || b["error"] != "step_up_required" || b["scope"] != scope || b["tier"] != "dangerous" {
			t.Fatalf("%s %s without step-up = %d %s", c.method, c.target, rec.Code, rec.Body)
		}
	}
	refused(call{method: "POST", target: "/api/users", body: `{"login":"carol"}`}, UserCreateScope)
	if rec := doCall(t, h, call{method: "GET", target: "/api/users", cookie: owner}); strings.Contains(rec.Body.String(), `"carol"`) {
		t.Fatal("account created without a step-up")
	}
	stepUpWith(t, h, owner, UserCreateScope)
	rec := doCall(t, h, call{method: "POST", target: "/api/users", body: `{"login":"carol"}`, cookie: owner})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with step-up = %d %s", rec.Code, rec.Body)
	}
	id := decode(t, rec)["user"].(map[string]any)["id"].(string)
	// The grant was single use: a second account needs another confirmation.
	refused(call{method: "POST", target: "/api/users", body: `{"login":"dave"}`}, UserCreateScope)

	for _, c := range []struct{ action, scope string }{
		{"disable", "user_disable:" + id}, {"enable", "user_enable:" + id}, {"reset-password", "user_password_reset:" + id},
	} {
		refused(call{method: "POST", target: "/api/users/" + id + "/" + c.action}, c.scope)
		stepUpWith(t, h, owner, c.scope)
		if rec := doCall(t, h, call{method: "POST", target: "/api/users/" + id + "/" + c.action, cookie: owner}); rec.Code/100 != 2 {
			t.Fatalf("%s with step-up = %d %s", c.action, rec.Code, rec.Body)
		}
	}
	// A grant for one account does not open another one.
	stepUpWith(t, h, owner, "user_disable:"+id)
	refused(call{method: "POST", target: "/api/users/u-owner/disable"}, "user_disable:u-owner")
	// An unknown account is refused before any prompt.
	if rec := doCall(t, h, call{method: "POST", target: "/api/users/nope/disable", cookie: owner}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown account = %d %s", rec.Code, rec.Body)
	}
}

// KIN-441 AC: without a step-up handler account changes are refused (fail closed).
func TestAccountChangesRefusedWithoutStepUpHandler(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.accounts.StepUp = nil
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	for _, c := range []call{
		{method: "POST", target: "/api/users", body: `{"login":"carol"}`},
		{method: "POST", target: "/api/users/u-alice/disable"},
		{method: "POST", target: "/api/users/u-alice/enable"},
		{method: "POST", target: "/api/users/u-alice/reset-password"},
	} {
		c.cookie = owner
		wantError(t, doCall(t, e.h, c), http.StatusForbidden, "step_up_required")
	}
}

// KIN-441 AC: a new Telegram bot token needs a fresh step-up; a member is refused without a prompt.
func TestTelegramBotTokenNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	body := `{"botUsername":"kindev_bot","appShortName":"app","botToken":"` + fakeBotToken + `"}`
	rec := doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: owner, body: body})
	if b := decode(t, rec); rec.Code != http.StatusForbidden || b["error"] != "step_up_required" || b["scope"] != TelegramBotScope {
		t.Fatalf("token without step-up = %d %s", rec.Code, rec.Body)
	}
	if _, err := e.vault.BotToken(t.Context()); err == nil {
		t.Fatal("bot token stored without a step-up")
	}
	wantError(t, doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: alice, body: body}), http.StatusForbidden, "forbidden")
	stepUpWith(t, e.h, owner, TelegramBotScope)
	if rec := doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: owner, body: body}); rec.Code != http.StatusOK {
		t.Fatalf("token with step-up = %d %s", rec.Code, rec.Body)
	}
	e.tgHTTP.StepUp = nil
	wantError(t, doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: owner, body: body}), http.StatusForbidden, "step_up_required")
}

// KIN-441 review: a refused request (malformed body, invalid settings, a login already taken, an unknown account) is
// answered before the step-up and keeps the single-use grant for the request that follows.
func TestRefusedAccountAndBotRequestsKeepTheGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")

	stepUpWith(t, e.h, owner, TelegramBotScope)
	for _, body := range []string{`{not json`, `{"botUsername":"x","appShortName":"app","botToken":"` + fakeBotToken + `"}`,
		`{"botUsername":"kindev_bot","appShortName":"app","botToken":"nope"}`} {
		rec := doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: owner, body: body})
		if rec.Code/100 != 4 || rec.Code == http.StatusForbidden {
			t.Fatalf("bad settings %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := doCall(t, e.h, call{method: "PUT", target: "/api/telegram/settings", cookie: owner,
		body: `{"botUsername":"kindev_bot","appShortName":"app","botToken":"` + fakeBotToken + `"}`}); rec.Code != http.StatusOK {
		t.Fatalf("valid settings with the kept grant = %d %s", rec.Code, rec.Body)
	}

	stepUpWith(t, e.h, owner, UserCreateScope)
	for _, c := range []struct {
		body string
		code int
	}{{`{not json`, http.StatusBadRequest}, {`{"login":"a"}`, http.StatusUnprocessableEntity}, {`{"login":"alice"}`, http.StatusConflict}} {
		if rec := doCall(t, e.h, call{method: "POST", target: "/api/users", cookie: owner, body: c.body}); rec.Code != c.code {
			t.Fatalf("create %s = %d %s, want %d", c.body, rec.Code, rec.Body, c.code)
		}
	}
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/users", cookie: owner, body: `{"login":"carol"}`}); rec.Code != http.StatusCreated {
		t.Fatalf("create with the kept grant = %d %s", rec.Code, rec.Body)
	}

	stepUpWith(t, e.h, owner, "user_disable:u-alice")
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/users/nope/disable", cookie: owner}), http.StatusNotFound, "user_not_found")
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/users/u-alice/disable", cookie: owner}); rec.Code != http.StatusNoContent {
		t.Fatalf("disable with the kept grant = %d %s", rec.Code, rec.Body)
	}
}
