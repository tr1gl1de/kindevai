package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/passkeys"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// signInGuard counts every sign-in method: password, passkeys and a linked Telegram account (KIN-149).
func signInGuard(d *sql.DB) *app.SignInGuard {
	return &app.SignInGuard{Users: sqlite.NewUserRepository(d), Telegram: sqlite.NewTelegramRepository(d),
		Passkeys: sqlite.NewPasskeyRepository(d)}
}

// recoveryPasskeys gives Owner recovery (KIN-149) the passkey store: list on the recovery page, revoke all.
type recoveryPasskeys struct{ repo *sqlite.PasskeyRepository }

func (r recoveryPasskeys) ListByUser(ctx context.Context, userID string) ([]app.PasskeyInfo, error) {
	keys, err := r.repo.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]app.PasskeyInfo, 0, len(keys))
	for _, k := range keys {
		out = append(out, app.PasskeyInfo{ID: k.ID, Name: string(k.Name), CreatedAt: k.CreatedAt})
	}
	return out, nil
}

func (r recoveryPasskeys) DeleteByUser(ctx context.Context, userID string) (int, error) {
	return r.repo.DeleteByUser(ctx, userID)
}

// newPasskeys wires passkey registration and management (KIN-147) and passkey sign-in (KIN-150), which shares the
// per-address sign-in limiter with password sign-in and is offered by GET /api/auth/methods. The relying party
// comes only from --public-url; main refuses to start when its origins cannot share one RP ID.
func newPasskeys(inst *bootstrap.Installation, id *identityModule, audit *auditModule, rp identity.RelyingPartyConfig,
	logger *slog.Logger) *httpapi.PasskeysHandler {
	if rp.Unavailable != "" {
		logger.Warn("passkeys unavailable at the public URL", "reason", rp.Unavailable)
	}
	h := &httpapi.PasskeysHandler{
		Service: &app.PasskeyService{
			Repo:      sqlite.NewPasskeyRepository(inst.DB),
			Ceremony:  passkeys.Ceremony{Logger: logger},
			Users:     sqlite.NewUserRepository(inst.DB),
			Sessions:  sqlite.NewSessionRepository(inst.DB),
			Passwords: id.Hasher,
			Guard:     signInGuard(inst.DB), // KIN-149: never remove the last way to sign in
			Tx:        db.Transactor{DB: inst.DB},
			Audit:     audit.Service,
			Outbox:    id.Outbox, // KIN-150 suspected-clone alert
			Now:       time.Now,
			Rand:      rand.Reader,
			NewID:     rand.Text,
			Logger:    logger,
		},
		RP:           rp,
		Limiter:      ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		LoginLimiter: id.Auth.IPLimiter,
		Logger:       logger,
	}
	h.Service.GrantRevoker = sqlite.NewStepUpRepository(inst.DB) // KIN-440: removing a passkey revokes step-up grants
	id.Methods.Passkeys = h
	if id.Recovery != nil { // KIN-443: a passwordless Owner enrols a passkey on the recovery page
		id.Recovery.RP = rp
		id.Recovery.Service.Enrolment = h.Service
	}
	return h
}
