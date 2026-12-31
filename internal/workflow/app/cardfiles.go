package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Local tracker card attachments (KIN-250, RFC KB KIN-A-34 §3.4): the tracker keeps its own rows and files, but a
// card file is received under the plan chat's rules (ReceiveFile: sniffed type, per-file limit, the shared upload
// slots and quota) and reaches the planner of the card's task the way a plan chat file does (execution.assign with a
// download token per file, GET /runner/attachments/{id}); the publish leak guard lists the card's files too.

// CardFiles are the attachments of local tracker cards as the workflow needs them (implemented over the tracker's
// app API in cmd/ai-platform). Every method runs on the caller's transaction.
type CardFiles interface {
	// LiveCardFiles lists the card's stored files, oldest first (purged ones are left out).
	LiveCardFiles(ctx context.Context, issueID string) ([]domain.Attachment, error)
	// CardFileDigests are the digests of every file the card ever carried (purged ones too).
	CardFileDigests(ctx context.Context, issueID string) ([]FileDigest, error)
	// OpenCardFile opens a stored card file (domain.ErrNotFound when there is none or it was purged).
	OpenCardFile(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error)
	// CardFileBytes is the size of all stored card files (they count against the attachments quota).
	CardFileBytes(ctx context.Context) (int64, error)
}

// ChatFiles are the files of the orchestrator's chat messages as the workflow needs them (implemented over the
// orchestrator's app API in cmd/ai-platform): they are received through ReceiveFile like a card's, count against the same
// quota and reach the run that answers their message through the same download endpoint.
type ChatFiles interface {
	// OpenChatFile opens a sent chat file (domain.ErrNotFound when there is none, or it was not sent yet).
	OpenChatFile(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error)
	// ChatFileBytes is the size of all stored chat files.
	ChatFileBytes(ctx context.Context) (int64, error)
}

// ReceivedFile is a file stored through ReceiveFile.
type ReceivedFile struct {
	Name        string // domain.AttachmentName of the client's name
	ContentType string // sniffed
	Kind        domain.AttachmentKind
	Size        int64
	SHA256      string // hex
}

// FileWriter streams r into the caller's new file, at most max bytes (ErrFileTooLarge beyond: nothing is kept), and
// returns its size and hex SHA-256.
type FileWriter func(r io.Reader, max int64) (int64, string, error)

// ReceiveFile takes a file of another context (a local tracker card's attachment, KIN-250) under the plan chat's
// rules: one of the upload slots and room for a whole file in the installation's quota, the type sniffed from the
// bytes (refused before anything is written), at most MaxFileBytes. The caller calls release once its row is
// committed or the upload failed: until then the file's room in the quota stays reserved.
func (s *Service) ReceiveFile(ctx context.Context, userID, name string, body io.Reader, write FileWriter) (ReceivedFile, func(), error) {
	if s.Attachments == nil || s.Uploads == nil {
		return ReceivedFile{}, nil, ErrAttachmentsUnavailable
	}
	lim := s.attachmentLimits()
	release, err := s.reserveUpload(ctx, userID, lim)
	if err != nil {
		return ReceivedFile{}, nil, err
	}
	f, err := receive(name, body, lim, write)
	if err != nil {
		release()
		return ReceivedFile{}, nil, err
	}
	return f, release, nil
}

// receive sniffs the file's type from its first bytes and streams it to write, bounded by MaxFileBytes.
func receive(name string, body io.Reader, lim domain.AttachmentLimits, write FileWriter) (ReceivedFile, error) {
	name = domain.AttachmentName(name)
	head := make([]byte, domain.SniffBytes)
	n, err := io.ReadFull(body, head)
	complete := errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
	if err != nil && !complete {
		return ReceivedFile{}, fmt.Errorf("receiving the attachment: %w", err)
	}
	head = head[:n]
	ct, kind, err := domain.SniffAttachment(name, head, complete)
	if err != nil {
		return ReceivedFile{}, err
	}
	size, sum, err := write(io.MultiReader(bytes.NewReader(head), body), lim.MaxFileBytes)
	if errors.Is(err, ErrFileTooLarge) {
		return ReceivedFile{}, &domain.AttachmentError{Code: domain.AttachmentFileTooLarge, Limit: lim.MaxFileBytes}
	}
	if err != nil {
		return ReceivedFile{}, err
	}
	return ReceivedFile{Name: name, ContentType: ct, Kind: kind, Size: size, SHA256: sum}, nil
}

// storedBytes is the size of every stored attachment: the plan chat's, the cards' (KIN-250) and the orchestrator
// chats'.
func (s *Service) storedBytes(ctx context.Context) (int64, error) {
	used, err := s.Attachments.AttachmentBytes(ctx)
	if err != nil {
		return used, err
	}
	if s.CardFiles != nil {
		cards, err := s.CardFiles.CardFileBytes(ctx)
		if err != nil {
			return used, err
		}
		used += cards
	}
	if s.ChatFiles != nil {
		chats, err := s.ChatFiles.ChatFileBytes(ctx)
		if err != nil {
			return used, err
		}
		used += chats
	}
	return used, nil
}

// cardFiles are the stored files of the task's local card (none for other tasks or without the tracker).
func (s *Service) cardFiles(ctx context.Context, t domain.Task) ([]domain.Attachment, error) {
	if s.CardFiles == nil || t.LocalIssueID == "" {
		return nil, nil
	}
	files, err := s.CardFiles.LiveCardFiles(ctx, t.LocalIssueID)
	if err != nil {
		return nil, fmt.Errorf("card files of %s: %w", t.ID, err)
	}
	return files, nil
}
