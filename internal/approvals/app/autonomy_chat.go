package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// The project's autonomy level set from the project chat. It is a narrower door than SetAutonomy: one of two levels
// for the whole project, nothing else. RequireCI, the CLI permission bypass, AutoDecide, the members' permit, the pause
// and the repositories' own settings stay with the settings page, with one exception that only tightens: switching
// off also takes the merge and the release PR from repositories whose own setting has them.
//
// The rules of SetAutonomy hold here too: the platform Owner only, and a widening needs every warning of the project
// confirmed. Who the principal is, that the request is the Owner's own message and the step-up are the caller's to
// establish (the orchestrator and its HTTP API); this file never takes a level from text.

// AutonomySourceChat is the "source" detail of an autonomy.updated entry made from the project chat.
const AutonomySourceChat = "chat"

// ErrAutonomyChanged: the project's level is no longer the one the Owner was shown when they confirmed.
var ErrAutonomyChanged = errors.New("the autonomy level changed meanwhile")

// ChatLevelInput is the level to set from the chat.
type ChatLevelInput struct {
	Level        domain.Level      // review or full
	Acknowledged []domain.Exposure // the warnings the Owner was shown on the card
	// From is the level the Owner was shown as the current one; the change is refused with ErrAutonomyChanged when it
	// is another by now. "" binds nothing (a switch-off, which needs no card).
	From domain.Level
}

// ChatLevelChange is what setting the level does, or did.
type ChatLevelChange struct {
	From, To domain.Level
	Changed  bool // false: everything is as asked already, nothing is stored or audited
	// Widens: the agent may do more afterwards; such a change needs a confirmation and the warnings.
	Widens bool
	// Warnings are the project's warnings a widening must be confirmed with; empty otherwise.
	Warnings []domain.Exposure
	// Tightened names the repositories whose own setting loses the merge and the release PR (a switch-off only).
	Tightened []string
}

// chatLevel is the project's autonomy now and at the level, and what the change amounts to. It checks the Owner, the
// project and the level, and nothing about the confirmation.
func (s *Service) chatLevel(ctx context.Context, p auth.Principal, projectID string, level domain.Level) (
	old, next domain.ProjectAutonomy, c ChatLevelChange, err error) {
	if !p.Owner {
		return old, next, c, domain.ErrForbidden
	}
	if !domain.ChatLevel(level) {
		return old, next, c, &domain.ValidationError{Field: "level", Code: "level_unknown"}
	}
	v, err := s.ProjectAutonomy(ctx, p, projectID)
	if err != nil {
		return old, next, c, err
	}
	now := s.now()
	at := func(was domain.AutonomySetting) domain.AutonomySetting {
		to := was.AtLevel(level)
		if to == was.Autonomy {
			return was // unchanged: keeps its author and date
		}
		return domain.AutonomySetting{Autonomy: to, ByID: p.UserID, By: p.Login, At: now}
	}
	old = domain.ProjectAutonomy{Project: v.Project, Repositories: map[string]domain.AutonomySetting{}, MemberPermit: v.MemberPermit}
	next = domain.ProjectAutonomy{Project: at(v.Project), Repositories: map[string]domain.AutonomySetting{}, MemberPermit: v.MemberPermit}
	for _, r := range v.Repositories {
		if r.Own == nil {
			continue
		}
		key := domain.RepositoryKey(r.Repository)
		old.Repositories[key], next.Repositories[key] = *r.Own, *r.Own
		if level != domain.LevelReview { // a repository's own setting is widened on the settings page only
			continue
		}
		if next.Repositories[key] = at(*r.Own); next.Repositories[key] != *r.Own {
			c.Tightened = append(c.Tightened, r.Repository)
		}
	}
	c.From, c.To = old.Project.Level(), next.Project.Level()
	c.Changed = old.Project.Autonomy != next.Project.Autonomy || len(c.Tightened) > 0
	if c.Widens = more(old.Project.Autonomy, next.Project.Autonomy); c.Widens {
		for _, e := range v.Exposures {
			c.Warnings = append(c.Warnings, e.Code)
		}
	}
	return old, next, c, nil
}

// AutonomyLevelFromChat says, without changing anything, what setting the level from the chat would do: the card
// shows it (was → will be, the warnings to confirm). Owner only.
func (s *Service) AutonomyLevelFromChat(ctx context.Context, p auth.Principal, projectID string, level domain.Level) (ChatLevelChange, error) {
	_, _, c, err := s.chatLevel(ctx, p, projectID, level)
	return c, err
}

// CheckAutonomyLevelFromChat refuses an input SetAutonomyLevelFromChat would refuse, without changing anything: the
// API checks before it spends the Owner's step-up confirmation.
func (s *Service) CheckAutonomyLevelFromChat(ctx context.Context, p auth.Principal, projectID string, in ChatLevelInput) (ChatLevelChange, error) {
	_, _, c, err := s.nextChatLevel(ctx, p, projectID, in)
	return c, err
}

// nextChatLevel is chatLevel with the confirmation checked: the level the Owner was shown is still the current one,
// and a widening has every warning of the project acknowledged.
func (s *Service) nextChatLevel(ctx context.Context, p auth.Principal, projectID string, in ChatLevelInput) (
	old, next domain.ProjectAutonomy, c ChatLevelChange, err error) {
	old, next, c, err = s.chatLevel(ctx, p, projectID, in.Level)
	if err != nil {
		return old, next, c, err
	}
	if in.From != "" && in.From != c.From {
		return old, next, c, ErrAutonomyChanged
	}
	var missing []domain.Exposure
	for _, e := range c.Warnings {
		if !slices.Contains(in.Acknowledged, e) {
			missing = append(missing, e)
		}
	}
	if len(missing) > 0 {
		return old, next, c, &ExposureError{Missing: missing}
	}
	return old, next, c, nil
}

// SetAutonomyLevelFromChat sets the project's level from the project chat (Owner only; for a widening the caller asks
// for the Owner's confirmation and a step-up first). Like SetAutonomy it applies to every action from now on, also of
// running tasks, and never answers an approval already requested. The audit entry is autonomy.updated with
// source=chat, the Owner as the actor and old → new.
func (s *Service) SetAutonomyLevelFromChat(ctx context.Context, p auth.Principal, projectID string, in ChatLevelInput) (ChatLevelChange, error) {
	var out ChatLevelChange
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		old, next, c, err := s.nextChatLevel(ctx, p, projectID, in)
		if err != nil {
			return err
		}
		if out = c; !c.Changed {
			return nil
		}
		d := map[string]string{"source": AutonomySourceChat}
		if old.Project.Autonomy != next.Project.Autonomy {
			d["level"] = string(c.From) + " → " + string(c.To)
			d["project"] = describe(&old.Project) + " → " + describe(&next.Project)
		}
		var changed []string
		for _, key := range unionKeys(old.Repositories, next.Repositories) {
			if o, n := old.Repositories[key], next.Repositories[key]; o.Autonomy != n.Autonomy {
				changed = append(changed, key+": "+describe(&o)+" → "+describe(&n))
			}
		}
		auditapp.AddList(d, "repositories", changed)
		if c.Widens && len(c.Warnings) > 0 {
			var codes []string
			for _, e := range c.Warnings { // those of the project now, each acknowledged
				codes = append(codes, string(e))
			}
			d["warningsShown"] = strings.Join(codes, ", ")
		}
		if err := s.Autonomy.SaveAutonomy(ctx, projectID, next); err != nil {
			return fmt.Errorf("saving agent autonomy: %w", err)
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindAutonomyUpdated,
			ProjectID: projectID, Subject: "project:" + projectID, Details: d})
	})
	if err != nil {
		return ChatLevelChange{}, err
	}
	return out, nil
}
