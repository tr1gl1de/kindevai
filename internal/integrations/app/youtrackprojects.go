package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// TopicYouTrackProjects reads the projects the YouTrack token can see (KIN-321).
const TopicYouTrackProjects = "youtrack.list_projects"

// MaxProjectChoices bounds one answer of YouTrackProjects; a longer list is narrowed by the search.
const MaxProjectChoices = 100

// ErrYouTrackResponse: YouTrack answered with something that is not a list of projects.
var ErrYouTrackResponse = errors.New("unusable youtrack response")

// YouTrackProjectSource lists the projects a token can see, at most limit; more reports that there are others.
type YouTrackProjectSource interface {
	Projects(ctx context.Context, baseURL string, token domain.Secret, limit int) (ps []domain.YouTrackProject, more bool, err error)
}

// YouTrackProjectStore keeps the list; every method runs on the caller's transaction.
type YouTrackProjectStore interface {
	YouTrackProjectList(ctx context.Context) (domain.YouTrackProjectList, error)
	SaveYouTrackProjectList(ctx context.Context, l domain.YouTrackProjectList) error
	ReplaceYouTrackProjects(ctx context.Context, ps []domain.YouTrackProject) error
	ClearYouTrackProjects(ctx context.Context) error
	YouTrackProjects(ctx context.Context) ([]domain.YouTrackProject, error)
	HasYouTrackProject(ctx context.Context, shortName string) (bool, error)
	// YouTrackBindings maps every linked short name to its project's id.
	YouTrackBindings(ctx context.Context) (map[string]string, error)
}

// YouTrackProjectChoice is a project to choose; LinkedTo is the project that already has it.
type YouTrackProjectChoice struct {
	domain.YouTrackProject
	LinkedTo *ProjectRef
}

// YouTrackProjectsView is what the Owner chooses from. Total counts the matches, Choices holds the first of them.
type YouTrackProjectsView struct {
	List    domain.YouTrackProjectList
	Choices []YouTrackProjectChoice
	Total   int
}

// YouTrackProjects lists the projects the token can see as of the last reading, filtered by query (Owner only).
func (s *Service) YouTrackProjects(ctx context.Context, actor auth.Principal, query string) (YouTrackProjectsView, error) {
	if err := ownerOnly(actor); err != nil {
		return YouTrackProjectsView{}, err
	}
	if _, err := s.Store.YouTrack(ctx); err != nil {
		return YouTrackProjectsView{}, err
	}
	return s.youtrackProjects(ctx, query)
}

func (s *Service) youtrackProjects(ctx context.Context, query string) (YouTrackProjectsView, error) {
	var v YouTrackProjectsView
	var err error
	if v.List, err = s.Store.YouTrackProjectList(ctx); err != nil {
		return v, err
	}
	v.List.Check = v.List.Check.At(s.Now())
	all, err := s.Store.YouTrackProjects(ctx)
	if err != nil {
		return v, err
	}
	linked, err := s.Store.YouTrackBindings(ctx)
	if err != nil {
		return v, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	for _, p := range all {
		if q != "" && !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(strings.ToLower(p.ShortName), q) {
			continue
		}
		if v.Total++; len(v.Choices) == MaxProjectChoices {
			continue
		}
		c := YouTrackProjectChoice{YouTrackProject: p}
		if id := linked[p.ShortName]; id != "" {
			ref, err := s.Projects.Lookup(ctx, id)
			if err != nil {
				return v, fmt.Errorf("looking up the linked project: %w", err)
			}
			c.LinkedTo = &ref
		}
		v.Choices = append(v.Choices, c)
	}
	return v, nil
}

// RefreshYouTrackProjects has the projects read again in the background (Owner only); a reading on its way is enough.
func (s *Service) RefreshYouTrackProjects(ctx context.Context, actor auth.Principal) (YouTrackProjectsView, error) {
	if err := ownerOnly(actor); err != nil {
		return YouTrackProjectsView{}, err
	}
	var v YouTrackProjectsView
	err := s.inTx(ctx, func(ctx context.Context) error {
		if _, err := s.Store.YouTrack(ctx); err != nil {
			return err
		}
		if err := s.readYouTrackProjects(ctx); err != nil {
			return err
		}
		var err error
		v, err = s.youtrackProjects(ctx, "")
		return err
	})
	return v, err
}

// readYouTrackProjects queues a reading in the caller's transaction unless one is running.
func (s *Service) readYouTrackProjects(ctx context.Context) error {
	l, err := s.Store.YouTrackProjectList(ctx)
	if err != nil {
		return err
	}
	if l.Check.Running(s.Now()) {
		return nil
	}
	id := s.NewID()
	payload, err := json.Marshal(checkPayload{CheckID: id})
	if err != nil {
		return fmt.Errorf("encoding project listing: %w", err)
	}
	l.Check.Start(id, s.Now())
	if err := s.Store.SaveYouTrackProjectList(ctx, l); err != nil {
		return err
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterYouTrack, Topic: TopicYouTrackProjects,
		Key: "youtrack-projects/" + id, Payload: payload}); err != nil {
		return fmt.Errorf("enqueueing project listing: %w", err)
	}
	return nil
}

// HandleYouTrackProjects is the outbox handler of TopicYouTrackProjects. Like the connection test, a failure is a result
// the Owner sees, not a delivery error; the projects read before stay. A superseded reading is dropped.
func (s *Service) HandleYouTrackProjects(ctx context.Context, d messaging.Delivery) error {
	var p checkPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.CheckID == "" {
		return messaging.Permanent(errors.New("malformed project listing payload"))
	}
	current := func(ctx context.Context) (domain.YouTrackProjectList, bool, error) {
		l, err := s.Store.YouTrackProjectList(ctx)
		return l, l.Check.Status == domain.CheckPending && l.Check.ID == p.CheckID, err
	}
	if _, ok, err := current(ctx); err != nil || !ok {
		return err
	}
	settings, err := s.YouTrackSettings(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil // disconnected meanwhile
	}
	var ps []domain.YouTrackProject
	var more bool
	res := domain.CheckResult{OK: true}
	switch {
	case errors.Is(err, domain.ErrSecretNotSet):
		res = domain.CheckResult{Code: "not_configured"}
	case err != nil:
		return err
	default:
		if ps, more, err = s.YouTrackLister.Projects(ctx, settings.BaseURL, settings.Token, domain.MaxYouTrackProjects); err != nil {
			res = listingFailure(err)
		}
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		l, ok, err := current(ctx)
		if err != nil || !ok {
			return err
		}
		now := s.Now()
		l.Check.Finish(p.CheckID, res, now)
		if res.OK {
			l.ReadAt, l.Truncated = &now, more
			if err := s.Store.ReplaceYouTrackProjects(ctx, domain.YouTrackProjects(ps)); err != nil {
				return err
			}
		}
		return s.Store.SaveYouTrackProjectList(ctx, l)
	})
}

// listingFailure names a failed reading with the codes of the connection test.
func listingFailure(err error) domain.CheckResult {
	var st *StatusError
	switch {
	case errors.As(err, &st):
		r := domain.CheckResult{Code: "unexpected_status", Detail: fmt.Sprintf("HTTP %d", st.Status)}
		switch {
		case st.Status == 401 || st.Status == 403:
			r.Code = "unauthorized"
		case st.Status >= 300 && st.Status < 400:
			r.Code = "redirected"
		}
		return r
	case errors.Is(err, domain.ErrNotFound):
		return domain.CheckResult{Code: "not_found"}
	case errors.Is(err, ErrYouTrackResponse):
		return domain.CheckResult{Code: "bad_response"}
	default:
		return domain.CheckResult{Code: "unreachable", Detail: redact.Text(err.Error())}
	}
}

// youtrackLink is what the list knows about a linked short name.
func (s *Service) youtrackLink(ctx context.Context, shortName string) (domain.LinkVerdict, error) {
	l, err := s.Store.YouTrackProjectList(ctx)
	if err != nil {
		return "", err
	}
	found, err := s.Store.HasYouTrackProject(ctx, shortName)
	if err != nil {
		return "", err
	}
	return l.Verdict(found, s.Now()), nil
}
