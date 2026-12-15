package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// What a person gives with a task (KIN-368): its description and files. A task with a card has both on the card; any
// other task keeps them itself, the files in the plan chat's store under its limits, quota and retention. They are
// untrusted data: they reach the planner and the implementers of its plan as fenced text and listed files, and change
// neither scope nor permissions. Files are added only before the first plan, and the implementers get what the planner
// was given, so nothing comes in behind an approval.

// UploadTaskFile adds a file to a task that was not planned yet (whoever may work on it; domain.ErrInvalidTransition later,
// domain.ErrNotFound for a task p does not see). The limits are those of one chat message (*domain.AttachmentError).
func (s *Service) UploadTaskFile(ctx context.Context, p auth.Principal, taskID, name string, body io.Reader) (domain.Attachment, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, err
	}
	lim := s.attachmentLimits()
	check := func(ctx context.Context, size int64) (domain.Task, error) {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return t, err
		}
		if err := s.mayWork(ctx, p, t); err != nil {
			return t, err
		}
		if t.State != domain.TaskCreated || t.LocalIssueID != "" {
			return t, fmt.Errorf("task %s: add a file in %s: %w", t.ID, t.State, domain.ErrInvalidTransition)
		}
		files, err := s.Attachments.TaskFiles(ctx, t.ID)
		if err != nil {
			return t, err
		}
		return t, lim.CheckDraft(slices.DeleteFunc(files, domain.Attachment.Purged), size)
	}
	t, err := check(ctx, 1)
	if err != nil {
		return domain.Attachment{}, err
	}
	release, err := s.reserveUpload(ctx, p.UserID, lim)
	if err != nil {
		return domain.Attachment{}, err
	}
	defer release()
	a := domain.Attachment{ID: s.NewID(), TaskID: t.ID, TaskFile: true, UploadedBy: p.UserID, CreatedAt: s.now()}
	f, err := receive(name, body, lim, func(r io.Reader, max int64) (int64, string, error) {
		return s.AttachmentFiles.Write(ctx, t.ID, a.ID, r, max)
	})
	if err != nil {
		return domain.Attachment{}, err
	}
	a.Name, a.ContentType, a.Kind, a.Size, a.SHA256 = f.Name, f.ContentType, f.Kind, f.Size, f.SHA256
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := check(ctx, a.Size) // again: the task may have been planned during the upload
		if err != nil {
			return err
		}
		if err := s.Attachments.CreateAttachment(ctx, &a); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskFileAdded, ProjectID: t.ProjectID,
			Subject: "task:" + t.ID, Details: map[string]string{"attachment": a.ID, "name": a.Name,
				"size": strconv.FormatInt(a.Size, 10), "contentType": a.ContentType, "sha256": a.SHA256}})
	})
	if err != nil {
		_ = s.AttachmentFiles.Remove(t.ID, a.ID)
		return domain.Attachment{}, err
	}
	return a, nil
}

// requestFiles are the stored files of the request: the card's, or the task's own.
func (s *Service) requestFiles(ctx context.Context, t domain.Task) ([]domain.Attachment, error) {
	if t.LocalIssueID != "" {
		return s.cardFiles(ctx, t)
	}
	if s.Attachments == nil {
		return nil, nil
	}
	files, err := s.Attachments.TaskFiles(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("files of %s: %w", t.ID, err)
	}
	return slices.DeleteFunc(files, domain.Attachment.Purged), nil
}

// planRequest is the request a plan was made from, for the steps that carry it out.
type planRequest struct {
	Context domain.PlanningContext
	Files   []domain.Attachment
	Notes   []domain.AgentNote // KIN-398: the person's messages while the task works
}

// planRequest reads what the planner of the task's plan was given: that text, not today's, and those files that are
// still stored. A later planner run that failed left the plan, and any approval of it, as they were, so what it was given
// does not count (KIN-384). A task that no planner planned (the demo) has its description only.
func (s *Service) planRequest(ctx context.Context, t domain.Task) (planRequest, error) {
	req, err := s.plannedRequest(ctx, t)
	if err != nil {
		return req, err
	}
	req.Notes, err = s.workNotes(ctx, t.ID)
	return req, err
}

func (s *Service) plannedRequest(ctx context.Context, t domain.Task) (planRequest, error) {
	if s.Planning != nil {
		run, err := s.Planning.LatestPlannedRun(ctx, t.ID)
		if err == nil {
			files, err := s.requestFiles(ctx, t)
			if err != nil {
				return planRequest{}, err
			}
			return planRequest{Context: run.Context, Files: slices.DeleteFunc(files, func(a domain.Attachment) bool {
				return !slices.Contains(run.Files, a.ID)
			})}, nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return planRequest{}, err
		}
	}
	text, err := s.Repo.TaskDescription(ctx, t.ID)
	return planRequest{Context: domain.PlanningContext{IssueText: text}}, err
}

// TaskFilesOn reports that tasks and cards take files in this process.
func (s *Service) TaskFilesOn() bool {
	return s.attachmentsOn() == nil && s.attachmentLimits().Quota > 0
}
