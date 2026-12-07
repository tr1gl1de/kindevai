package app

import (
	"context"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KindSetupGuideDismissed is recorded when the Owner hides the "Finish setup" guide for the installation.
const KindSetupGuideDismissed = "setup.guide_dismissed"

// SetupGuideStore keeps the installation-wide dismissal of the setup guide (KIN-146). The steps' progress is
// never stored: the web UI derives it from the real state (projects, GitHub, runners, Telegram).
type SetupGuideStore interface {
	// GuideDismissedAt returns when the guide was dismissed, or nil.
	GuideDismissedAt(ctx context.Context) (*time.Time, error)
	SaveGuideDismissed(ctx context.Context, at time.Time) error
}

// SetupGuideView is the Owner's view of the guide setting.
type SetupGuideView struct {
	Dismissed   bool
	DismissedAt *time.Time
}

// SetupGuideService reads and dismisses the setup guide; Owner only.
type SetupGuideService struct {
	Store SetupGuideStore
	Tx    TxRunner
	Audit AuditLog
	Now   func() time.Time
}

// Guide reports whether the guide was dismissed.
func (s *SetupGuideService) Guide(ctx context.Context, actor auth.Principal) (SetupGuideView, error) {
	if err := ownerOnly(actor); err != nil {
		return SetupGuideView{}, err
	}
	at, err := s.Store.GuideDismissedAt(ctx)
	if err != nil {
		return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
	}
	return SetupGuideView{Dismissed: at != nil, DismissedAt: at}, nil
}

// Dismiss hides the guide for good; repeating it keeps the first time and records nothing.
func (s *SetupGuideService) Dismiss(ctx context.Context, actor auth.Principal) (SetupGuideView, error) {
	if err := ownerOnly(actor); err != nil {
		return SetupGuideView{}, err
	}
	var v SetupGuideView
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		at, err := s.Store.GuideDismissedAt(ctx)
		if err != nil {
			return err
		}
		if at != nil {
			v = SetupGuideView{Dismissed: true, DismissedAt: at}
			return nil
		}
		now := s.Now().UTC()
		if err := s.Store.SaveGuideDismissed(ctx, now); err != nil {
			return err
		}
		v = SetupGuideView{Dismissed: true, DismissedAt: &now}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(actor.UserID, actor.Login),
			Kind: KindSetupGuideDismissed, Subject: "setup:guide"})
	})
	if err != nil {
		return SetupGuideView{}, fmt.Errorf("dismissing setup guide: %w", err)
	}
	return v, nil
}
