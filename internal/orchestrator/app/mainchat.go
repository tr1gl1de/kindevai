package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// The main chat (KIN-652): one conversation of a person over all the projects whose AI they may manage. It runs on the same
// code as a project's chat; only its reach differs, and it is read again on every call, never remembered from the time the
// conversation began. It is the person's own: nobody else reads it, whatever their rights.

// ProjectLister lists the projects whose AI the account may manage now (Access.CanManage), in a stable order; none for an
// unknown or disabled account.
type ProjectLister interface {
	Projects(ctx context.Context, userID string) ([]domain.ProjectRef, error)
}

// withheldText stands for an answer written from a project its reader may no longer manage.
const withheldText = "This answer was about a project you no longer manage, so it is not shown."

// scope is the projects the chat covers for the account now; none when it may not use the chat.
func (s *Service) scope(ctx context.Context, chat, userID string) ([]domain.ProjectRef, error) {
	if owner, ok := domain.MainOwner(chat); ok {
		if owner != userID || s.Projects == nil {
			return nil, nil
		}
		return s.Projects.Projects(ctx, userID)
	}
	ok, err := s.Access.CanManage(ctx, chat, userID)
	if err != nil || !ok {
		return nil, err
	}
	return []domain.ProjectRef{{ID: chat}}, nil
}

// reach is scope for a request; domain.ErrNotFound when the person may not use the chat.
func (s *Service) reach(ctx context.Context, p auth.Principal, chat string) ([]domain.ProjectRef, error) {
	refs, err := s.scope(ctx, chat, p.UserID)
	if err != nil {
		return nil, fmt.Errorf("checking access: %w", err)
	}
	if len(refs) == 0 {
		// Not told apart from a project that does not exist: nobody outside learns it is there.
		return nil, domain.ErrNotFound
	}
	return refs, nil
}

func ids(refs []domain.ProjectRef) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.ID
	}
	return out
}

// within reports that every one of the projects is in the scope.
func within(projects []string, refs []domain.ProjectRef) bool {
	return !slices.ContainsFunc(projects, func(id string) bool {
		return !slices.ContainsFunc(refs, func(r domain.ProjectRef) bool { return r.ID == id })
	})
}

// withhold hides the answers that were written from a project outside the scope.
func withhold(list []domain.Message, refs []domain.ProjectRef) {
	for i := range list {
		if !within(list[i].Projects, refs) {
			list[i].Text, list[i].Notice = withheldText, domain.Notice{Code: domain.NoticeWithheld}
		}
	}
}

// byProject gives fn the records of each project at once and keeps what it changes in them; records of no project are left
// alone.
func byProject(recs []domain.ActionRecord, fn func(projectID string, group []domain.ActionRecord) error) error {
	at := map[string][]int{}
	var order []string
	for i, r := range recs {
		if r.ProjectID == "" {
			continue
		}
		if at[r.ProjectID] == nil {
			order = append(order, r.ProjectID)
		}
		at[r.ProjectID] = append(at[r.ProjectID], i)
	}
	for _, id := range order {
		group := make([]domain.ActionRecord, 0, len(at[id]))
		for _, i := range at[id] {
			group = append(group, recs[i])
		}
		if err := fn(id, group); err != nil {
			return err
		}
		for n, i := range at[id] {
			recs[i] = group[n]
		}
	}
	return nil
}

// refuseOutside records an action of a main chat that acts in no project of the owner's: a card in their chat without the
// model's text, and an audit entry that names the project asked for.
func (s *Service) refuseOutside(ctx context.Context, p auth.Principal, rec domain.ActionRecord, payload []byte) (domain.ActionRecord, error) {
	asked := prefix(rec.ProjectID, domain.MaxIDLen)
	rec.ProjectID, rec.Payload, rec.Status = "", "", domain.StatusRejected
	act, err := domain.ParseAction(payload)
	switch {
	case err != nil:
		rec.Reason = domain.ReasonMalformed
	case asked != "":
		rec.Type, rec.Reason = string(act.Type), domain.ReasonOtherProject
	default:
		rec.Type, rec.Reason = string(act.Type), domain.ReasonForeignTask
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, rec.Chat(), s.NewID(), s.Now())
		if err != nil {
			return err
		}
		rec.SessionID, rec.ID = sess.ID, s.NewID()
		if rec, err = s.Repo.AddAction(ctx, rec); err != nil {
			return err
		}
		e := s.entry(p, rec, KindActionRejected, rec.Status, rec.Reason)
		e.ProjectID = asked
		return s.Audit.Record(ctx, e)
	})
	return rec, err
}

// refuseUncovered records an action for a project the run could not be told of (KIN-653): a card that names the project
// and why, without the model's text, and nothing is executed.
func (s *Service) refuseUncovered(ctx context.Context, p auth.Principal, chat, projectID, messageID string, payload []byte) (domain.ActionRecord, error) {
	rec := domain.ActionRecord{ProjectID: projectID, ActorID: p.UserID, MessageID: messageID, Status: domain.StatusRejected,
		Reason: domain.ReasonNotCovered, PayloadHash: domain.PayloadHash(payload), CreatedAt: s.Now()}
	if owner, ok := domain.MainOwner(chat); ok {
		rec.OwnerID = owner
	}
	if act, err := domain.ParseAction(payload); err == nil {
		rec.Type = string(act.Type)
	} else {
		rec.Reason = domain.ReasonMalformed
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		sess, err := s.Repo.SessionOf(ctx, chat, s.NewID(), s.Now())
		if err != nil {
			return err
		}
		rec.SessionID, rec.ID = sess.ID, s.NewID()
		if rec, err = s.Repo.AddAction(ctx, rec); err != nil {
			return err
		}
		return s.Audit.Record(ctx, s.entry(p, rec, KindActionRejected, rec.Status, rec.Reason))
	})
	return rec, err
}

// refuseForbidden audits an action of a caller who may not use the chat or the project: nothing is stored in it.
func (s *Service) refuseForbidden(ctx context.Context, p auth.Principal, rec domain.ActionRecord) (domain.ActionRecord, error) {
	rec.Status, rec.Reason = domain.StatusRejected, domain.ReasonForbidden
	e := s.entry(p, rec, KindActionRejected, rec.Status, rec.Reason)
	e.Subject = "project:" + rec.ProjectID
	rec.Payload = ""
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.Audit.Record(ctx, e) }); err != nil {
		return rec, err
	}
	return rec, domain.ErrNotFound
}

// sameChoice reports that two held cards are candidates of one choice: asked by one message, of one kind, and saying the
// same thing to be done (title, text, stage, start), so that only the target differs. The panel groups them the same way:
// what was not shown as part of the choice is not dropped with it.
func sameChoice(a, b domain.ActionRecord) bool {
	if a.MessageID != b.MessageID || a.Type != b.Type {
		return false
	}
	x, xerr := domain.ParseAction([]byte(a.Payload))
	y, yerr := domain.ParseAction([]byte(b.Payload))
	if xerr != nil || yerr != nil {
		return false
	}
	return x.Choice && y.Choice && x.Title == y.Title && x.Text == y.Text && x.Stage == y.Stage && x.Start == y.Start
}
