package app

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Files of chat messages. Whoever may write to a chat uploads a file: it is their draft until they send it with a
// message, and theirs alone until then. A sent file is read by everybody who may read the chat, and the run that answers
// its message is given it as data (Runs.start). The files are received under the plan chat's rules (FileIntake: the type
// from the bytes, the size limit, the upload slots and the installation's quota). Drafts never sent expire and a file
// goes with its message (SweepAttachments).

// AttachmentRepository stores the files' rows on the caller's transaction.
type AttachmentRepository interface {
	// CreateAttachment stores a draft; domain.ErrNotFound when its chat is gone.
	CreateAttachment(ctx context.Context, a domain.Attachment) error
	Attachment(ctx context.Context, id string) (domain.Attachment, error) // domain.ErrNotFound
	// DraftAttachments are the person's drafts of the chat's session, oldest first.
	DraftAttachments(ctx context.Context, sessionID, userID string) ([]domain.Attachment, error)
	// UserDraftBytes is the size of the person's drafts over all chats.
	UserDraftBytes(ctx context.Context, userID string) (int64, error)
	// BindAttachments makes drafts a message's files; domain.ErrConflict when one is no longer a draft.
	BindAttachments(ctx context.Context, ids []string, messageID string) error
	// DeleteDraft deletes the row only while it is a draft and reports whether it did.
	DeleteDraft(ctx context.Context, id string) (bool, error)
	// MessageAttachments are the files of these messages by message id, each list oldest first.
	MessageAttachments(ctx context.Context, messageIDs []string) (map[string][]domain.Attachment, error)
	StaleDrafts(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error)
	// AttachmentIDs reports which of ids have a row.
	AttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error)
	AttachmentBytes(ctx context.Context) (int64, error)
}

// FileStore holds the files' bytes, one directory per chat session.
type FileStore interface {
	Open(sessionID, id string) (io.ReadSeekCloser, error)
	// Remove deletes a stored file or one being written (missing: no error).
	Remove(sessionID, name string) error
	// Walk visits every stored file and every one being written.
	Walk(fn func(sessionID, name string, mod time.Time) error) error
}

// StoredFile is a file FileIntake received.
type StoredFile struct {
	Name        string // a display name made of the client's: never a path
	ContentType string // sniffed
	Kind        string
	Size        int64
	SHA256      string // hex
}

// FileIntake receives a file under the installation's rules for uploads.
type FileIntake interface {
	Limits() domain.AttachmentLimits
	// Receive streams body into the new file (sessionID, id). It refuses with *domain.AttachmentError (the type, the
	// size, the quota, too many uploads at once), leaving nothing behind. The caller calls release once its row is
	// committed or the upload failed: until then the file's room in the quota stays reserved.
	Receive(ctx context.Context, userID, sessionID, id, name string, body io.Reader) (StoredFile, func(), error)
}

// Audit event kinds of the chats' files.
const (
	KindAttachmentUploaded = "orchestrator.attachment_uploaded"
	KindAttachmentRemoved  = "orchestrator.attachment_removed"
)

// Housekeeping of the files.
const (
	// DraftTTL is how long a file that was never sent is kept.
	DraftTTL = 24 * time.Hour
	// orphanGrace keeps a file without a row (an upload being committed or written) this long.
	orphanGrace      = time.Hour
	attachmentsBatch = 500
)

func (s *Service) attachmentsOn() error {
	if s.Attachments == nil || s.Files == nil || s.Intake == nil {
		return domain.ErrAttachmentsOff
	}
	return nil
}

// AttachmentLimits are the bounds of a message's files, for whoever may use the chat.
func (s *Service) AttachmentLimits(ctx context.Context, p auth.Principal, chat string) (domain.AttachmentLimits, error) {
	if err := s.authorize(ctx, p, chat); err != nil {
		return domain.AttachmentLimits{}, err
	}
	if err := s.attachmentsOn(); err != nil {
		return domain.AttachmentLimits{}, err
	}
	return s.Intake.Limits(), nil
}

// fileEntry is the audit entry about a chat's file.
func fileEntry(p auth.Principal, kind string, a domain.Attachment, details map[string]string) auditapp.Entry {
	e := auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind, ProjectID: a.Chat, Subject: "orchestrator_attachment:" + a.ID, Details: details}
	if _, main := domain.MainOwner(a.Chat); main {
		e.ProjectID, e.Details["chat"] = "", "main"
	}
	return e
}

// UploadAttachment stores body as p's draft for their next message in the chat. Only who may use the chat uploads
// (domain.ErrNotFound otherwise); the type is decided from the bytes and the name is made a display name; the limits
// refuse with *domain.AttachmentError.
func (s *Service) UploadAttachment(ctx context.Context, p auth.Principal, chat, name string, body io.Reader) (domain.Attachment, error) {
	if err := s.authorize(ctx, p, chat); err != nil {
		return domain.Attachment{}, err
	}
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, err
	}
	lim := s.Intake.Limits()
	sess, err := s.Repo.SessionOf(ctx, chat, s.NewID(), s.Now())
	if err != nil {
		return domain.Attachment{}, err
	}
	// Before a byte is read: a person at their bounds does not make the platform receive a file to refuse it.
	if err := s.mayDraft(ctx, sess.ID, p.UserID, 1, lim); err != nil {
		return domain.Attachment{}, err
	}
	a := domain.Attachment{ID: s.NewID(), SessionID: sess.ID, Chat: chat, UploadedBy: p.UserID, CreatedAt: s.Now().UTC()}
	f, release, err := s.Intake.Receive(ctx, p.UserID, sess.ID, a.ID, name, body)
	if err != nil {
		return domain.Attachment{}, err
	}
	defer release()
	a.Name, a.ContentType, a.Kind, a.Size, a.SHA256 = f.Name, f.ContentType, f.Kind, f.Size, f.SHA256
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.authorize(ctx, p, chat); err != nil { // the upload took its time
			return err
		}
		if err := s.mayDraft(ctx, sess.ID, p.UserID, a.Size, lim); err != nil {
			return err
		}
		if err := s.Attachments.CreateAttachment(ctx, a); err != nil {
			return err
		}
		return s.Audit.Record(ctx, fileEntry(p, KindAttachmentUploaded, a, map[string]string{"name": a.Name,
			"size": strconv.FormatInt(a.Size, 10), "contentType": a.ContentType, "sha256": a.SHA256}))
	})
	if err != nil {
		_ = s.Files.Remove(sess.ID, a.ID) // best effort: the sweep removes a file left behind
		return domain.Attachment{}, err
	}
	return a, nil
}

// mayDraft checks that a further file of size may join the person's drafts: those of the chat (one message's worth) and
// theirs over all chats.
func (s *Service) mayDraft(ctx context.Context, sessionID, userID string, size int64, lim domain.AttachmentLimits) error {
	drafts, err := s.Attachments.DraftAttachments(ctx, sessionID, userID)
	if err != nil {
		return err
	}
	if err := lim.CheckDraft(drafts, size); err != nil {
		return err
	}
	used, err := s.Attachments.UserDraftBytes(ctx, userID)
	if err != nil {
		return err
	}
	return lim.CheckUserDrafts(used, size)
}

// attachment reads a file of the chat as p may see it: a sent one for whoever may use the chat, a draft for its uploader
// alone. Anything else is domain.ErrNotFound, not told apart from a file that does not exist.
func (s *Service) attachment(ctx context.Context, p auth.Principal, chat, id string) (domain.Attachment, error) {
	if err := s.authorize(ctx, p, chat); err != nil {
		return domain.Attachment{}, err
	}
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, err
	}
	a, err := s.Attachments.Attachment(ctx, id)
	if err != nil {
		return domain.Attachment{}, err
	}
	if a.Chat != chat || a.Draft() && a.UploadedBy != p.UserID {
		return domain.Attachment{}, domain.ErrNotFound
	}
	return a, nil
}

// OpenAttachment opens a file of the chat for p (see attachment).
func (s *Service) OpenAttachment(ctx context.Context, p auth.Principal, chat, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	a, err := s.attachment(ctx, p, chat, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	f, err := s.Files.Open(a.SessionID, a.ID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return a, f, nil
}

// RemoveAttachment deletes p's own draft before it is sent. A sent file stays with its message (domain.ErrAttachmentSent):
// it goes when the history's retention removes the message.
func (s *Service) RemoveAttachment(ctx context.Context, p auth.Principal, chat, id string) error {
	a, err := s.attachment(ctx, p, chat, id)
	if err != nil {
		return err
	}
	if !a.Draft() {
		return domain.ErrAttachmentSent
	}
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		deleted, err := s.Attachments.DeleteDraft(ctx, a.ID)
		if err != nil {
			return err
		}
		if !deleted {
			return domain.ErrAttachmentSent // sent meanwhile, from another device
		}
		return s.Audit.Record(ctx, fileEntry(p, KindAttachmentRemoved, a, map[string]string{"name": a.Name}))
	}); err != nil {
		return err
	}
	_ = s.Files.Remove(a.SessionID, a.ID) // best effort: the sweep removes a file left behind
	return nil
}

// PostMessageWith is PostMessageKeyed for a message sent with files: attachments are the ids of p's drafts in the chat,
// which become the message's in the transaction that stores it. With at least one the text may be empty. A file that is
// not p's draft here (another person's, another chat's, sent already) refuses the message with domain.ErrUnknownAttachment
// and stores nothing; the message's bounds refuse with *domain.AttachmentError. A replay of the key returns the first
// message as it was sent.
func (s *Service) PostMessageWith(ctx context.Context, p auth.Principal, chat, text, key string, attachments []string) (out domain.Message, replayed bool, err error) {
	ids := slices.Compact(slices.Sorted(slices.Values(attachments)))
	if len(ids) == 0 {
		return s.PostMessageKeyed(ctx, p, chat, text, key)
	}
	if err := s.authorize(ctx, p, chat); err != nil {
		return domain.Message{}, false, err
	}
	if err := s.attachmentsOn(); err != nil {
		return domain.Message{}, false, err
	}
	lim := s.Intake.Limits()
	if len(ids) > lim.MaxFiles {
		return domain.Message{}, false, &domain.AttachmentError{Code: domain.AttachmentTooManyFiles, Limit: int64(lim.MaxFiles)}
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if out, replayed, err = s.post(context.WithValue(ctx, sentFilesKey{}, len(ids)), p, chat, text, key, domain.OriginPanel); err != nil || replayed {
			return err
		}
		files := make([]domain.Attachment, 0, len(ids))
		for _, id := range ids {
			a, err := s.Attachments.Attachment(ctx, id)
			if errors.Is(err, domain.ErrNotFound) || err == nil && (a.Chat != chat || a.UploadedBy != p.UserID || !a.Draft()) {
				return domain.ErrUnknownAttachment
			}
			if err != nil {
				return err
			}
			files = append(files, a)
		}
		if err := lim.CheckMessage(files); err != nil {
			return err
		}
		if err := s.Attachments.BindAttachments(ctx, ids, out.ID); errors.Is(err, domain.ErrConflict) {
			return domain.ErrUnknownAttachment // sent meanwhile with another message
		} else if err != nil {
			return err
		}
		slices.SortFunc(files, func(a, b domain.Attachment) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
		})
		for i := range files {
			files[i].MessageID = out.ID
		}
		out.Attachments = files
		return nil
	})
	if err != nil {
		return domain.Message{}, false, err
	}
	if replayed {
		one := []domain.Message{out}
		s.withAttachments(ctx, one)
		out = one[0]
	}
	return out, replayed, nil
}

// sentFilesKey carries, to post, how many files the message is sent with: with at least one its text may be empty.
type sentFilesKey struct{}

func sentFiles(ctx context.Context) int {
	n, _ := ctx.Value(sentFilesKey{}).(int)
	return n
}

// messageFiles reads the files of the user messages among list with one lookup, by message id; none when the chats
// store no files.
func (s *Service) messageFiles(ctx context.Context, list []domain.Message) (map[string][]domain.Attachment, error) {
	if s.Attachments == nil {
		return nil, nil
	}
	ids := make([]string, 0, len(list))
	for _, m := range list {
		if m.Role == domain.RoleUser {
			ids = append(ids, m.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return s.Attachments.MessageAttachments(ctx, ids)
}

// withAttachments adds their files to the messages. A reader gets the messages without them when the lookup fails: that
// is only logged.
func (s *Service) withAttachments(ctx context.Context, list []domain.Message) {
	by, err := s.messageFiles(ctx, list)
	if err != nil && s.Logger != nil {
		s.Logger.Warn("orchestrator: the messages' files not read", "err", err)
	}
	for i := range list {
		if files := by[list[i].ID]; len(files) > 0 {
			list[i].Attachments = files
		}
	}
}

// OpenStoredAttachment opens a sent file for the run that answers its message. Trusted: the caller checked the runner's
// token and that its attempt is current.
func (s *Service) OpenStoredAttachment(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if s.Attachments == nil || s.Files == nil {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	a, err := s.Attachments.Attachment(ctx, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if a.Draft() {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	f, err := s.Files.Open(a.SessionID, a.ID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return a, f, nil
}

// StoredAttachmentBytes is the size of the chats' stored files: they count against the installation's quota.
func (s *Service) StoredAttachmentBytes(ctx context.Context) (int64, error) {
	if s.Attachments == nil {
		return 0, nil
	}
	return s.Attachments.AttachmentBytes(ctx)
}

// SweepAttachments removes the drafts older than DraftTTL and the stored files without a row, older than an hour: their
// message went with the history's retention, their chat with its project or account, or their upload never committed. It
// returns how many files it removed.
func (s *Service) SweepAttachments(ctx context.Context) (int, error) {
	if err := s.attachmentsOn(); err != nil {
		return 0, nil //nolint:nilerr // nothing is stored
	}
	now, removed := s.Now(), 0
	var failed []error
	for {
		stale, err := s.Attachments.StaleDrafts(ctx, now.Add(-DraftTTL), attachmentsBatch)
		if err != nil {
			return removed, err
		}
		progress := 0
		for _, a := range stale {
			// Only while still a draft: one sent meanwhile stays with its message.
			deleted, err := s.Attachments.DeleteDraft(ctx, a.ID)
			if err != nil {
				return removed, err
			}
			if !deleted {
				continue
			}
			progress++
			if err := s.Files.Remove(a.SessionID, a.ID); err != nil {
				failed = append(failed, err) // the file is an orphan now: the walk takes it later
				continue
			}
			removed++
		}
		if len(stale) < attachmentsBatch || progress == 0 {
			break
		}
	}
	type file struct{ dir, name string }
	var batch []file
	flush := func() error {
		ids := make([]string, 0, len(batch))
		for _, f := range batch {
			ids = append(ids, f.name)
		}
		known, err := s.Attachments.AttachmentIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, f := range batch {
			if known[f.name] {
				continue
			}
			if err := s.Files.Remove(f.dir, f.name); err != nil {
				failed = append(failed, err)
				continue
			}
			removed++
		}
		batch = batch[:0]
		return nil
	}
	err := s.Files.Walk(func(dir, name string, mod time.Time) error {
		if now.Sub(mod) < orphanGrace {
			return nil
		}
		if batch = append(batch, file{dir, name}); len(batch) >= attachmentsBatch {
			return flush()
		}
		return nil
	})
	if err == nil && len(batch) > 0 {
		err = flush()
	}
	if err != nil {
		return removed, err
	}
	return removed, errors.Join(failed...)
}
