package app

import (
	"context"
	"fmt"
	"slices"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// "Members may start agents" (KIN-384). A start spends the Owner's AI subscription and runs code on the Owner's
// machines, so only the Owner changes the setting, and the API asks for a step-up to turn it on.

// Audit event kinds of the setting.
const (
	KindMemberStartsOn              = "project.member_starts_on"
	KindMemberStartsOff             = "project.member_starts_off"
	KindMemberStartsNoticeDismissed = "project.member_starts_notice_dismissed"
)

// MemberStarts returns the project's setting (the Owner and the project's admins).
func (s *Service) MemberStarts(ctx context.Context, a domain.Actor, projectID string) (domain.MemberStarts, error) {
	_, acc, err := s.access(ctx, a, projectID)
	if err != nil {
		return domain.MemberStarts{}, err
	}
	if !acc.CanManageAI() {
		return domain.MemberStarts{}, domain.ErrForbidden
	}
	return s.Repo.MemberStarts(ctx, projectID)
}

// CheckMemberStarts refuses a change SetMemberStarts would refuse: the API checks before it spends a step-up.
func (s *Service) CheckMemberStarts(ctx context.Context, a domain.Actor, projectIDs []string) error {
	if !a.Owner {
		for _, id := range projectIDs {
			if _, _, err := s.access(ctx, a, id); err != nil { // an outsider learns nothing about the project
				return err
			}
		}
		return domain.ErrForbidden
	}
	if len(projectIDs) == 0 {
		return &domain.ValidationError{Field: "projects", Code: "projects_required"}
	}
	for _, id := range projectIDs {
		if _, err := s.Repo.ByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// SetMemberStarts decides for the projects at once (Owner only). It applies to every start from now on. Deciding what
// is already decided changes and records nothing.
func (s *Service) SetMemberStarts(ctx context.Context, a domain.Actor, projectIDs []string, enabled bool) error {
	if err := s.CheckMemberStarts(ctx, a, projectIDs); err != nil {
		return err
	}
	kind := KindMemberStartsOff
	if enabled {
		kind = KindMemberStartsOn
	}
	return s.eachProject(ctx, a, kind, projectIDs, func(m *domain.MemberStarts) bool {
		if m.Decided && m.Enabled == enabled {
			return false
		}
		*m = s.decision(a, enabled)
		return true
	})
}

// AllowFromNotice allows it in the projects of the notice; one decided meanwhile keeps its decision.
func (s *Service) AllowFromNotice(ctx context.Context, a domain.Actor, projectIDs []string) error {
	if err := s.CheckMemberStarts(ctx, a, projectIDs); err != nil {
		return err
	}
	return s.eachProject(ctx, a, KindMemberStartsOn, projectIDs, func(m *domain.MemberStarts) bool {
		if m.Decided {
			return false
		}
		*m = s.decision(a, true)
		return true
	})
}

func (s *Service) decision(a domain.Actor, enabled bool) domain.MemberStarts {
	return domain.MemberStarts{Decided: true, Enabled: enabled, ByID: a.UserID, By: a.Login, At: s.Now()}
}

// MemberStartsNotice lists the projects from before the setting whose members cannot start agents, until the Owner
// decides or closes the notice. Nobody else has one.
func (s *Service) MemberStartsNotice(ctx context.Context, a domain.Actor) ([]domain.Project, error) {
	if !a.Owner {
		return nil, nil
	}
	return s.Repo.UndecidedMemberStarts(ctx)
}

// DismissMemberStartsNotice closes the notice for the projects it named; their members' rights stay as they are.
func (s *Service) DismissMemberStartsNotice(ctx context.Context, a domain.Actor, projectIDs []string) error {
	if err := s.CheckMemberStarts(ctx, a, projectIDs); err != nil {
		return err
	}
	return s.eachProject(ctx, a, KindMemberStartsNoticeDismissed, projectIDs, func(m *domain.MemberStarts) bool {
		if m.Decided || m.NoticeDismissed {
			return false
		}
		m.NoticeDismissed = true
		return true
	})
}

// eachProject saves and audits, in one transaction, the setting of every project that change reports as changed.
func (s *Service) eachProject(ctx context.Context, a domain.Actor, kind string, projectIDs []string,
	change func(*domain.MemberStarts) bool) error {
	if s.Audit == nil || s.Tx == nil {
		return errNoAuditLog
	}
	ids := slices.Clone(projectIDs)
	slices.Sort(ids)
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		for _, id := range slices.Compact(ids) {
			m, err := s.Repo.MemberStarts(ctx, id)
			if err != nil {
				return err
			}
			if !change(&m) {
				continue
			}
			if err := s.Repo.SaveMemberStarts(ctx, id, m); err != nil {
				return fmt.Errorf("saving who may start agents: %w", err)
			}
			if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(a.UserID, a.Login), Kind: kind, ProjectID: id,
				Subject: "project:" + id}); err != nil {
				return err
			}
		}
		return nil
	})
}
