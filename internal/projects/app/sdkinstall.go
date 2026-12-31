package app

import (
	"context"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// "Runners install a missing SDK" (domain.SDKInstall). The runner then downloads and runs binaries on the Owner's
// machine, so only the Owner reads and changes the setting. It is on by default: turning it on again only restores
// what every project starts with.

// Audit event kinds of the setting.
const (
	KindSDKInstallOn  = "project.sdk_install_on"
	KindSDKInstallOff = "project.sdk_install_off"
)

// sdkInstallOwner refuses everybody but the Owner: someone who does not see the project learns nothing about it
// (ErrNotFound), anybody else is ErrForbidden.
func (s *Service) sdkInstallOwner(ctx context.Context, a domain.Actor, projectID string) error {
	if _, _, err := s.access(ctx, a, projectID); err != nil {
		return err
	}
	if !a.Owner {
		return domain.ErrForbidden
	}
	return nil
}

// SDKInstall returns the project's setting (Owner only).
func (s *Service) SDKInstall(ctx context.Context, a domain.Actor, projectID string) (domain.SDKInstall, error) {
	if err := s.sdkInstallOwner(ctx, a, projectID); err != nil {
		return domain.SDKInstall{}, err
	}
	return s.Repo.SDKInstall(ctx, projectID)
}

// SetSDKInstall turns the install on or off for the project (Owner only), from the next assignment on. Setting what
// is already in force (the default included) changes and records nothing.
func (s *Service) SetSDKInstall(ctx context.Context, a domain.Actor, projectID string, enabled bool) (domain.SDKInstall, error) {
	if err := s.sdkInstallOwner(ctx, a, projectID); err != nil {
		return domain.SDKInstall{}, err
	}
	if s.Audit == nil || s.Tx == nil {
		return domain.SDKInstall{}, errNoAuditLog
	}
	var out domain.SDKInstall
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		cur, err := s.Repo.SDKInstall(ctx, projectID)
		if err != nil {
			return err
		}
		if out = cur; cur.Allowed() == enabled {
			return nil
		}
		out = domain.SDKInstall{Decided: true, Enabled: enabled, ByID: a.UserID, By: a.Login, At: s.Now()}
		if err := s.Repo.SaveSDKInstall(ctx, projectID, out); err != nil {
			return fmt.Errorf("saving the SDK install setting: %w", err)
		}
		kind := KindSDKInstallOff
		if enabled {
			kind = KindSDKInstallOn
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(a.UserID, a.Login), Kind: kind, ProjectID: projectID,
			Subject: "project:" + projectID})
	})
	return out, err
}

// SDKInstallAllowed is the setting as the scheduler asks for it, in its transaction: trusted, no actor. A project
// without a decision allows it.
func (s *Service) SDKInstallAllowed(ctx context.Context, projectID string) (bool, error) {
	m, err := s.Repo.SDKInstall(ctx, projectID)
	if err != nil {
		return false, err
	}
	return m.Allowed(), nil
}
