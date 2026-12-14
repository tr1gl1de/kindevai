package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeCardFiles are the local tracker's card attachments as the workflow sees them (KIN-250).
type fakeCardFiles struct {
	live    map[string][]domain.Attachment // card id -> stored files
	digests map[string][]FileDigest
	bytes   int64
}

func (f fakeCardFiles) LiveCardFiles(_ context.Context, issueID string) ([]domain.Attachment, error) {
	return f.live[issueID], nil
}

func (f fakeCardFiles) CardFileDigests(_ context.Context, issueID string) ([]FileDigest, error) {
	return f.digests[issueID], nil
}

func (f fakeCardFiles) OpenCardFile(_ context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	for _, list := range f.live {
		for _, a := range list {
			if a.ID == id {
				return a, nopSeekCloser{bytes.NewReader([]byte("card file"))}, nil
			}
		}
	}
	return domain.Attachment{}, nil, domain.ErrNotFound
}

func (f fakeCardFiles) CardFileBytes(context.Context) (int64, error) { return f.bytes, nil }

type nopSeekCloser struct{ *bytes.Reader }

func (nopSeekCloser) Close() error { return nil }

// memWriter is a FileWriter into memory.
type memWriter struct{ got []byte }

func (m *memWriter) write(r io.Reader, max int64) (int64, string, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return 0, "", err
	}
	if int64(len(b)) > max {
		return 0, "", ErrFileTooLarge
	}
	m.got = b
	return int64(len(b)), "sum", nil
}

var pngHead = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 64)...)

// AC (KIN-250): a card attachment goes through the plan chat's rules: typed by its bytes (an unsupported or empty
// file is refused before anything is written), at most MaxFileBytes, an upload slot and room in the one quota that
// plan chat and card files share.
func TestReceiveFileFollowsThePlanChatRules(t *testing.T) {
	t.Parallel()
	lim := domain.AttachmentLimits{MaxFileBytes: 100, MaxMessageBytes: 100, MaxFiles: 1, Quota: 1000}
	s := &Service{Attachments: draftBytes{stored: 0}, Uploads: NewUploadGate(), AttachmentLimits: lim,
		CardFiles: fakeCardFiles{bytes: 500}}
	ctx := t.Context()
	var w memWriter
	f, release, err := s.ReceiveFile(ctx, "u1", "../shot.txt", bytes.NewReader(pngHead), w.write)
	if err != nil || f.Kind != domain.AttachmentImage || f.ContentType != "image/png" || f.Name != "shot.txt" ||
		f.Size != int64(len(pngHead)) || !bytes.Equal(w.got, pngHead) {
		t.Fatalf("png: %+v %v", f, err)
	}
	release()
	for name, c := range map[string]struct {
		body []byte
		code string
	}{
		"binary": {[]byte{0, 1, 2, 0xff, 0xfe, 0}, domain.AttachmentUnsupported},
		"empty":  {nil, domain.AttachmentEmpty},
		"big":    {[]byte(strings.Repeat("a", 101)), domain.AttachmentFileTooLarge},
	} {
		var w memWriter
		_, _, err := s.ReceiveFile(ctx, "u1", name+".txt", bytes.NewReader(c.body), w.write)
		if attachmentCode(err) != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
		if name != "big" && w.got != nil {
			t.Errorf("%s was written", name)
		}
	}
	s.CardFiles = fakeCardFiles{bytes: 950} // card files count against the shared quota
	if _, _, err := s.ReceiveFile(ctx, "u1", "a.txt", strings.NewReader("hi"), w.write); attachmentCode(err) != domain.AttachmentQuotaExceeded {
		t.Fatalf("over the shared quota: %v", err)
	}
	if _, err := s.reserveUpload(ctx, "u2", lim); attachmentCode(err) != domain.AttachmentQuotaExceeded {
		t.Fatalf("a plan chat upload ignores card files: %v", err)
	}
	if _, _, err := (&Service{}).ReceiveFile(ctx, "u1", "a.txt", strings.NewReader("hi"), w.write); !errors.Is(err, ErrAttachmentsUnavailable) {
		t.Fatalf("without attachments: %v", err)
	}
}

// AC (KIN-250): a task run for a local card gives its planner the card's stored files (through execution.assign and
// the runner download, as the plan chat's) and the prompt says so; the runner downloads them by id; the publish
// assignment's leak guard lists the card's files too (purged ones included).
func TestPlannerGetsTheCardsFiles(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	task := e.newTask(t, "")
	got := e.task(t, task.ID)
	got.LocalIssueID = "card1"
	if err := e.repo.SaveTask(t.Context(), &got); err != nil {
		t.Fatal(err)
	}
	files := []domain.Attachment{{ID: "f1", Name: "spec.pdf", Size: 10, SHA256: "aa", Kind: domain.AttachmentDocument,
		ContentType: "application/pdf", CreatedAt: time.Now()}}
	e.svc.CardFiles = fakeCardFiles{live: map[string][]domain.Attachment{"card1": files},
		digests: map[string][]FileDigest{"card1": {{SHA256: "bb", Size: 2}, {SHA256: "aa", Size: 10}}}}
	a := e.plan(t, task.ID)
	if len(a.Attachments) != 1 || a.Attachments[0].ID != "f1" || !strings.Contains(a.Prompt, "carries 1 attached file") {
		t.Fatalf("planner assignment attachments %+v", a.Attachments)
	}
	d, err := e.svc.attachmentDigests(t.Context(), e.task(t, task.ID))
	if err != nil || !slices.Equal(d, []FileDigest{{SHA256: "aa", Size: 10}, {SHA256: "bb", Size: 2}}) {
		t.Fatalf("leak guard digests %+v %v", d, err)
	}
	other := e.newTask(t, "")
	if b := e.plan(t, other.ID); len(b.Attachments) != 0 || strings.Contains(b.Prompt, "attached file") {
		t.Fatalf("a task without a card got files %+v", b.Attachments)
	}
}
