package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// KIN-589: a new address or token never replaces a connection that may work before YouTrack accepted it. The new settings
// wait beside the stored ones, are tested through the outbox like any connection test, and either take their place or are
// dropped with the reason shown.

// YouTrackCandidateStore keeps the settings under test; every method runs on the caller's transaction.
type YouTrackCandidateStore interface {
	YouTrackCandidate(ctx context.Context) (domain.YouTrackConnection, error) // domain.ErrNotConfigured
	SaveYouTrackCandidate(ctx context.Context, c domain.YouTrackConnection) error
	DeleteYouTrackCandidate(ctx context.Context) error
}

// YouTrackLinkedProject is a project linked to a YouTrack project.
type YouTrackLinkedProject struct {
	ProjectRef
	ShortName string
}

// linkedProjects lists the projects a change of the connection touches, by name.
func (s *Service) linkedProjects(ctx context.Context) ([]YouTrackLinkedProject, error) {
	bound, err := s.Store.YouTrackBindings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]YouTrackLinkedProject, 0, len(bound))
	for shortName, id := range bound {
		ref, err := s.Projects.Lookup(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("looking up a linked project: %w", err)
		}
		out = append(out, YouTrackLinkedProject{ProjectRef: ref, ShortName: shortName})
	}
	slices.SortFunc(out, func(a, b YouTrackLinkedProject) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ShortName, b.ShortName))
	})
	return out, nil
}

// candidate loads the settings under test, nil when there are none.
func (s *Service) candidate(ctx context.Context) (*domain.YouTrackConnection, error) {
	c, err := s.Store.YouTrackCandidate(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading youtrack candidate: %w", err)
	}
	return &c, nil
}

func (s *Service) shownCandidate(ctx context.Context) (*domain.YouTrackConnection, error) {
	c, err := s.candidate(ctx)
	if c != nil {
		c.Check = c.CheckAt(s.Now())
	}
	return c, err
}

// forgetYouTrackReads drops what was read by another user or from another server.
func (s *Service) forgetYouTrackReads(ctx context.Context) error {
	if err := s.Store.ClearYouTrackProjects(ctx); err != nil {
		return err
	}
	return s.Store.ClearBoards(ctx)
}

func (s *Service) dropCandidate(ctx context.Context) error {
	if err := s.Store.DeleteYouTrackCandidate(ctx); err != nil {
		return err
	}
	if err := s.Vault.Delete(ctx, domain.SecretYouTrackCandidateToken); err != nil {
		return fmt.Errorf("deleting youtrack candidate token: %w", err)
	}
	return nil
}

// settleCandidate reports whether new settings are being tested; refused or expired ones are forgotten.
func (s *Service) settleCandidate(ctx context.Context) (running bool, err error) {
	c, err := s.candidate(ctx)
	if err != nil || c == nil {
		return false, err
	}
	if c.CheckRunning(s.Now()) {
		return true, nil
	}
	return false, s.dropCandidate(ctx)
}

// testCandidate stores the new settings beside the connection and queues their test, in the caller's transaction. They
// replace earlier ones, whose test is then dropped.
func (s *Service) testCandidate(ctx context.Context, actor auth.Principal, baseURL string, tok domain.Secret) (*YouTrackView, error) {
	id, now := s.NewID(), s.Now()
	c := domain.NewYouTrackConnection(baseURL, now)
	c.StartCheck(id, now)
	if err := s.Vault.Put(ctx, domain.SecretYouTrackCandidateToken, tok, actor.UserID); err != nil {
		return nil, err
	}
	if err := s.Store.SaveYouTrackCandidate(ctx, c); err != nil {
		return nil, err
	}
	if err := s.enqueueCheck(ctx, id); err != nil {
		return nil, err
	}
	if err := s.record(ctx, auditapp.UserActor(actor), KindYouTrackChangeRequested, "", youtrackSubject,
		map[string]string{"baseUrl": baseURL, "checkId": id}); err != nil {
		return nil, err
	}
	return s.youtrackView(ctx)
}

// handleCandidateCheck runs the test checkID if it is the one of new settings (mine). Accepted settings become the
// connection; refused ones leave it as it is and lose their token.
func (s *Service) handleCandidateCheck(ctx context.Context, checkID string) (mine bool, err error) {
	var baseURL string
	var tok domain.Secret
	res := domain.CheckResult{Code: "timeout"} // delivered too late: the Owner was told that nothing changed
	probe := false
	// Address and token are read together: a token must never go to the address of other settings.
	err = s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.candidate(ctx)
		if err != nil || c == nil || c.Check.ID != checkID {
			return err
		}
		mine = true
		if c.Check.Status != domain.CheckPending || !c.CheckRunning(s.Now()) {
			return nil
		}
		probe, baseURL = true, c.BaseURL
		tok, err = s.Vault.Credential(ctx, domain.SecretYouTrackCandidateToken)
		return err
	})
	if err != nil || !mine {
		return mine, err
	}
	if probe {
		res = s.Probe.Probe(ctx, baseURL, tok)
		res.Code, res.Detail = redact.Text(res.Code), redact.Text(res.Detail) // as in HandleYouTrackCheck
	}
	applied := false
	err = s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.candidate(ctx)
		if err != nil || c == nil || !c.FinishCheck(checkID, res, s.Now()) {
			return err // superseded, disconnected or finished meanwhile
		}
		applied = true
		if res.OK {
			err = s.useCandidate(ctx, *c, tok)
		} else {
			err = errors.Join(s.Store.SaveYouTrackCandidate(ctx, *c), s.Vault.Delete(ctx, domain.SecretYouTrackCandidateToken))
		}
		if err != nil {
			return err
		}
		return s.record(ctx, auditapp.System(), KindYouTrackChecked, "", youtrackSubject,
			map[string]string{"checkId": checkID, "status": string(c.Check.Status), "code": c.Check.Code, "baseUrl": c.BaseURL})
	})
	if err == nil && applied {
		s.logger().Info("new youtrack settings tested", "check", checkID, "ok", res.OK, "code", res.Code)
	}
	return true, err
}

// useCandidate makes accepted settings the connection.
func (s *Service) useCandidate(ctx context.Context, c domain.YouTrackConnection, tok domain.Secret) error {
	meta, err := s.Vault.Meta(ctx, domain.SecretYouTrackCandidateToken)
	if err != nil {
		return err
	}
	if err := s.Vault.Put(ctx, domain.SecretYouTrackToken, tok, meta.UpdatedBy); err != nil {
		return err
	}
	c.UpdatedAt = s.Now()
	if err := s.Store.SaveYouTrack(ctx, c); err != nil {
		return err
	}
	if err := s.dropCandidate(ctx); err != nil {
		return err
	}
	if err := s.forgetYouTrackReads(ctx); err != nil {
		return err
	}
	if err := s.readYouTrackProjects(ctx); err != nil {
		return err
	}
	return s.record(ctx, auditapp.System(), KindYouTrackConfigured, "", youtrackSubject,
		map[string]string{"baseUrl": c.BaseURL, "tokenChanged": "true", "requestedBy": meta.UpdatedBy})
}
