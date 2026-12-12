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

// RepositoryProbe answers whether any project has a registered repository (the integrations context owns them).
type RepositoryProbe interface {
	AnyRepository(ctx context.Context) (bool, error)
}

// TrackerProbe answers whether any project takes its tasks from YouTrack (the tracker context owns the choice).
type TrackerProbe interface {
	AnyOnYouTrack(ctx context.Context) (bool, error)
}

// SetupGuideView is the Owner's view of the guide setting, with the facts the web UI cannot read cheaply itself.
type SetupGuideView struct {
	Dismissed   bool
	DismissedAt *time.Time
	// HasRepository: some project, however many there are, has a registered repository (KIN-162).
	HasRepository bool
	// UsesYouTrack: some project takes its tasks from YouTrack; otherwise a missing connection is not a problem (KIN-268).
	UsesYouTrack bool
	// PublicURL is the first --public-url origin ("" when none): the Telegram Mini App address (KIN-162).
	PublicURL string
}

// SetupGuideService reads and dismisses the setup guide; Owner only.
type SetupGuideService struct {
	Store        SetupGuideStore
	Tx           TxRunner
	Audit        AuditLog
	Now          func() time.Time
	Repositories RepositoryProbe // nil reports no repository
	Trackers     TrackerProbe    // nil reports no project on YouTrack
	PublicURL    string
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
	return s.withFacts(ctx, SetupGuideView{Dismissed: at != nil, DismissedAt: at})
}

// withFacts adds the installation facts to the view.
func (s *SetupGuideService) withFacts(ctx context.Context, v SetupGuideView) (SetupGuideView, error) {
	v.PublicURL = s.PublicURL
	var err error
	if s.Repositories != nil {
		if v.HasRepository, err = s.Repositories.AnyRepository(ctx); err != nil {
			return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
		}
	}
	if s.Trackers != nil {
		if v.UsesYouTrack, err = s.Trackers.AnyOnYouTrack(ctx); err != nil {
			return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
		}
	}
	return v, nil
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
	// The dismissal is committed: a failed facts read must not report it as failed (the client refetches the guide).
	if full, err := s.withFacts(ctx, v); err == nil {
		return full, nil
	}
	v.PublicURL = s.PublicURL
	return v, nil
}
