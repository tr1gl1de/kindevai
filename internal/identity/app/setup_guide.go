package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KindSetupGuideDismissed is recorded when the Owner hides the "Finish setup" guide for the installation.
const KindSetupGuideDismissed = "setup.guide_dismissed"

// KindSampleTaskStarted is recorded when the Owner starts the guide's sample task (KIN-282).
const KindSampleTaskStarted = "setup.sample_task_started"

// Why a sample task cannot start (KIN-282).
var (
	// ErrSampleNoRepository: no repository is registered, or GitHub has not confirmed it and its integration branch.
	ErrSampleNoRepository = errors.New("no repository is ready")
	// ErrSampleTracker: the project takes its tasks from YouTrack, so there is no card to start.
	ErrSampleTracker = errors.New("the project takes its tasks from YouTrack")
	// ErrSampleUnavailable: the planner is not configured in this process.
	ErrSampleUnavailable = errors.New("the agent is not available")
)

// SetupGuideStore keeps the installation-wide dismissal of the setup guide (KIN-146). The steps' progress is
// never stored: the web UI derives it from the real state (projects, GitHub, runners, Telegram).
type SetupGuideStore interface {
	// GuideDismissedAt returns when the guide was dismissed, or nil.
	GuideDismissedAt(ctx context.Context) (*time.Time, error)
	SaveGuideDismissed(ctx context.Context, at time.Time) error
	// SampleTask is the id of the latest sample task, "" when none was started.
	SampleTask(ctx context.Context) (string, error)
	SaveSampleTask(ctx context.Context, taskID string, at time.Time) error
}

// GuideRepository is the repository the guide works with: the first one registered, in whatever project.
type GuideRepository struct {
	ProjectID string
	FullName  string
	Branch    string // the integration branch
	Ready     bool   // read from GitHub without an error, and the integration branch exists
}

// RepositoryProbe finds the guide's repository, nil when none is registered (the integrations context owns them).
type RepositoryProbe interface {
	GuideRepository(ctx context.Context) (*GuideRepository, error)
}

// TaskProbe answers whether any task got as far as a pull request (the workflow context owns them): the guide is
// finished then, whatever changes later.
type TaskProbe interface {
	AnyPullRequest(ctx context.Context) (bool, error)
}

// SampleTasks starts the guide's harmless first task. Start joins the caller's transaction; the task it creates asks
// the Owner before it begins work and before anything is merged, whatever the project or the risk policy allows.
type SampleTasks interface {
	Start(ctx context.Context, p auth.Principal, projectID, language string) (taskID string, err error)
	// Open reports a task that is not finished: a second one is not started next to it.
	Open(ctx context.Context, taskID string) (bool, error)
}

// TrackerProbe answers whether any project takes its tasks from YouTrack (the tracker context owns the choice).
type TrackerProbe interface {
	AnyOnYouTrack(ctx context.Context) (bool, error)
}

// SetupGuideView is the Owner's view of the guide setting, with the facts the web UI cannot read cheaply itself.
type SetupGuideView struct {
	Dismissed   bool
	DismissedAt *time.Time
	// Repository is the one the guide works with; nil when no project, however many there are, has one (KIN-162).
	Repository *GuideRepository
	// HasPullRequest: some task got as far as a pull request, so setup is finished (KIN-282).
	HasPullRequest bool
	// SampleTaskID is the latest sample task, "" when none was started (KIN-282).
	SampleTaskID string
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
	Tasks        TaskProbe       // nil reports no pull request
	Samples      SampleTasks     // nil: no sample task can start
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
		if v.Repository, err = s.Repositories.GuideRepository(ctx); err != nil {
			return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
		}
	}
	if s.Tasks != nil {
		if v.HasPullRequest, err = s.Tasks.AnyPullRequest(ctx); err != nil {
			return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
		}
	}
	if v.SampleTaskID, err = s.Store.SampleTask(ctx); err != nil {
		return SetupGuideView{}, fmt.Errorf("reading setup guide: %w", err)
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

// StartSample starts the guide's first task in the project of its repository and returns the task's id. While the
// last one is not finished it returns that one: a second click, or a second tab, starts nothing.
func (s *SetupGuideService) StartSample(ctx context.Context, actor auth.Principal, language string) (string, error) {
	if err := ownerOnly(actor); err != nil {
		return "", err
	}
	if s.Samples == nil {
		return "", ErrSampleUnavailable
	}
	var id string
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		last, err := s.Store.SampleTask(ctx)
		if err != nil {
			return err
		}
		if last != "" {
			open, err := s.Samples.Open(ctx, last)
			if err != nil {
				return err
			}
			if open {
				id = last
				return nil
			}
		}
		var repo *GuideRepository
		if s.Repositories != nil {
			if repo, err = s.Repositories.GuideRepository(ctx); err != nil {
				return err
			}
		}
		if repo == nil || !repo.Ready {
			return ErrSampleNoRepository
		}
		if id, err = s.Samples.Start(ctx, actor, repo.ProjectID, language); err != nil {
			return err
		}
		if err := s.Store.SaveSampleTask(ctx, id, s.Now().UTC()); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(actor.UserID, actor.Login),
			Kind: KindSampleTaskStarted, ProjectID: repo.ProjectID, Subject: "task:" + id})
	})
	if err != nil {
		return "", fmt.Errorf("starting the sample task: %w", err)
	}
	return id, nil
}
