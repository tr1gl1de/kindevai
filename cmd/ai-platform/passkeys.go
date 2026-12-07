package main

import (
	"crypto/rand"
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
	"github.com/tr1gl1de/kindevai/internal/server"
)

// newPasskeys wires passkey registration and management (KIN-147). The relying party comes only from
// --public-url; main refuses to start when its origins cannot share one RP ID.
func newPasskeys(inst *bootstrap.Installation, id *identityModule, audit *auditModule, rp identity.RelyingPartyConfig,
	logger *slog.Logger) server.Module {
	if rp.Unavailable != "" {
		logger.Warn("passkeys unavailable at the public URL", "reason", rp.Unavailable)
	}
	return &httpapi.PasskeysHandler{
		Service: &app.PasskeyService{
			Repo:      sqlite.NewPasskeyRepository(inst.DB),
			Ceremony:  passkeys.Ceremony{Logger: logger},
			Users:     sqlite.NewUserRepository(inst.DB),
			Sessions:  sqlite.NewSessionRepository(inst.DB),
			Passwords: id.Hasher,
			// TODO(KIN-149): set Guard to the last-sign-in-method guard so a passwordless account cannot remove its
			// only passkey (harmless until passkey sign-in exists, KIN-150).
			Tx:     db.Transactor{DB: inst.DB},
			Audit:  audit.Service,
			Now:    time.Now,
			Rand:   rand.Reader,
			NewID:  rand.Text,
			Logger: logger,
		},
		RP:      rp,
		Limiter: ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		Logger:  logger,
	}
}
