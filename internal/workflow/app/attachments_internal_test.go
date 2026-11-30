package app

import (
	"context"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// draftBytes is an attachment repository that knows only sizes.
type draftBytes struct {
	AttachmentRepository
	stored, userDrafts int64
}

func (d draftBytes) AttachmentBytes(context.Context) (int64, error)        { return d.stored, nil }
func (d draftBytes) UserDraftBytes(context.Context, string) (int64, error) { return d.userDrafts, nil }

func attachmentCode(err error) string {
	var ae *domain.AttachmentError
	if errors.As(err, &ae) {
		return ae.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// AC (KIN-123): at most MaxConcurrentUploads uploads at once and MaxUserUploads per user (upload_busy); each holds
// room for a whole file in the quota, so concurrent uploads cannot overrun it; releasing frees both.
func TestUploadGate(t *testing.T) {
	t.Parallel()
	lim := domain.AttachmentLimits{MaxFileBytes: 100, MaxMessageBytes: 100, MaxFiles: 1, Quota: 1000}
	s := &Service{Attachments: draftBytes{stored: 0}, Uploads: NewUploadGate()}
	ctx := t.Context()
	var releases []func()
	take := func(user string) string {
		rel, err := s.reserveUpload(ctx, user, lim)
		if err == nil {
			releases = append(releases, rel)
		}
		return attachmentCode(err)
	}
	if c := take("a") + take("a"); c != "" {
		t.Fatalf("two of one user: %s", c)
	}
	if c := take("a"); c != domain.AttachmentUploadBusy {
		t.Fatalf("third of one user: %q", c)
	}
	if c := take("b") + take("c"); c != "" {
		t.Fatalf("other users: %s", c)
	}
	if c := take("d"); c != domain.AttachmentUploadBusy {
		t.Fatalf("fifth upload: %q", c)
	}
	for _, r := range releases {
		r()
	}
	releases = nil
	s.Attachments = draftBytes{stored: 750}
	if c := take("a") + take("b"); c != "" {
		t.Fatalf("within the quota: %s", c)
	}
	if c := take("c"); c != domain.AttachmentQuotaExceeded {
		t.Fatalf("the reservations fill the quota: %q", c)
	}
	releases[0]()
	if c := take("c"); c != "" {
		t.Fatalf("after a release: %q", c)
	}
	s.Attachments, lim.Quota = draftBytes{}, 0
	if c := take("e"); c != domain.AttachmentQuotaExceeded {
		t.Fatalf("quota 0 turns uploads off: %q", c)
	}
}

// AC: one user's drafts over all tasks are bounded (drafts_too_large), so they cannot fill the quota.
func TestUserDraftsBounded(t *testing.T) {
	t.Parallel()
	lim := domain.DefaultAttachmentLimits()
	max := UserDraftMessages * lim.MaxMessageBytes
	s := &Service{Attachments: draftBytes{userDrafts: max - 10}}
	if c := attachmentCode(s.checkUserDrafts(t.Context(), "u", 10, lim)); c != "" {
		t.Fatalf("at the bound: %q", c)
	}
	if c := attachmentCode(s.checkUserDrafts(t.Context(), "u", 11, lim)); c != domain.AttachmentDraftsTooLarge {
		t.Fatalf("over the bound: %q", c)
	}
}
