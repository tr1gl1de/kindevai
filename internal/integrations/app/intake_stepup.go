package app

import (
	"context"
	"errors"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KIN-452: read-only checks of the intake settings' use cases. Each answers the use case's own refusals without
// changing anything, so the HTTP layer asks for a step-up only for a request that would go through, and only when
// it loosens something.

// binding loads the project's binding, domain.ErrNotBound when it has none.
func (in *Intake) binding(ctx context.Context, projectID string) (domain.Binding, error) {
	b, err := in.Store.Binding(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.Binding{}, domain.ErrNotBound
	}
	return b, err
}

// CheckSetTriggerTag answers SetTriggerTag's refusals and reports whether the tag would change.
func (in *Intake) CheckSetTriggerTag(ctx context.Context, actor auth.Principal, projectID, tag string) (bool, error) {
	if err := ownerOnly(actor); err != nil {
		return false, err
	}
	t, err := domain.NewTriggerTag(tag)
	if err != nil {
		return false, err
	}
	b, err := in.binding(ctx, projectID)
	if err != nil {
		return false, err
	}
	return b.TriggerTag != t, nil
}

// CheckSetAutoPlan answers SetAutoPlan's refusals and reports whether the request turns automatic planning on.
func (in *Intake) CheckSetAutoPlan(ctx context.Context, actor auth.Principal, projectID string, on bool) (bool, error) {
	if err := in.mayManage(ctx, actor, projectID); err != nil {
		return false, err
	}
	b, err := in.binding(ctx, projectID)
	if err != nil {
		return false, err
	}
	return on && !b.AutoPlan, nil
}

// CheckSetStateMap answers SetStateMap's refusals (not allowed, an invalid map, an unbound project).
func (in *Intake) CheckSetStateMap(ctx context.Context, actor auth.Principal, projectID string, states map[string]string) error {
	if err := in.mayManage(ctx, actor, projectID); err != nil {
		return err
	}
	if _, err := domain.NewStateMap(states); err != nil {
		return err
	}
	_, err := in.StateMap(ctx, projectID)
	return err
}

// CheckLinkUser answers LinkUser's refusals (not the Owner, an invalid YouTrack login, an unknown account) and
// returns the account's id.
func (in *Intake) CheckLinkUser(ctx context.Context, actor auth.Principal, login, youtrackLogin string) (string, error) {
	if err := ownerOnly(actor); err != nil {
		return "", err
	}
	if _, err := domain.NewYouTrackLogin(youtrackLogin); err != nil {
		return "", err
	}
	u, err := in.Users.ByLogin(ctx, strings.TrimSpace(login))
	if errors.Is(err, domain.ErrNotFound) {
		return "", &domain.ValidationError{Field: "login", Code: "user_not_found"}
	}
	return u.ID, err
}

// CheckUnlinkUser answers UnlinkUser's refusal (not the Owner).
func (in *Intake) CheckUnlinkUser(_ context.Context, actor auth.Principal) error {
	return ownerOnly(actor)
}
