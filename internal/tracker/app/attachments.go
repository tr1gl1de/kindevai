package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Card attachments (KIN-250, RFC KB KIN-A-34 §3.4). Members who edit cards upload files to a card; anyone who sees
// the project downloads them; the uploader or a tracker manager deletes one (its row stays, marked deleted). Files
// are received under the plan chat's rules (FileIntake: the workflow context) and follow its retention
// (SweepAttachments); deleting a card deletes its files; the card's task's planner gets them (workflow CardFiles).

// Audit event kinds of card attachments.
const (
	KindAttachmentUploaded = "tracker.attachment_uploaded"
	KindAttachmentDeleted  = "tracker.attachment_deleted"
	// KindAttachmentsPurged: retention removed a card's files (its task finished, it is done, or they expired).
	KindAttachmentsPurged = "tracker.attachments_purged"
)

// ErrAttachmentsUnavailable: attachments are not configured in this process (HTTP 503).
var ErrAttachmentsUnavailable = errors.New("tracker: card attachments not configured")

// AttachmentRepository stores card attachment rows on the caller's transaction (adapters/sqlite).
type AttachmentRepository interface {
	CreateAttachment(ctx context.Context, a domain.Attachment) error
	Attachment(ctx context.Context, id string) (domain.Attachment, error) // domain.ErrNotFound
	// IssueAttachments lists a card's attachments, purged ones too, oldest first.
	IssueAttachments(ctx context.Context, issueID string) ([]domain.Attachment, error)
	// PurgeAttachments marks the stored ones of ids removed and reports how many it marked.
	PurgeAttachments(ctx context.Context, ids []string, reason domain.PurgeReason, at time.Time) (int, error)
	// AttachmentBytes is the size of the stored card files.
	AttachmentBytes(ctx context.Context) (int64, error)
	// LiveAttachmentIDs reports which ids name stored files.
	LiveAttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error)
	// CardsWithFiles lists the cards that store files, by id after afterID.
	CardsWithFiles(ctx context.Context, afterID string, limit int) ([]FileCard, error)
	// ExpiredAttachments lists stored files created before before, oldest first.
	ExpiredAttachments(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error)
}

// FileCard is a card that stores files, as retention sees it.
type FileCard struct {
	IssueID   string
	ProjectID string
	Done      bool      // in a done column
	DoneSince time.Time // its last move (or creation)
}

// StoredFile is a file FileIntake received.
type StoredFile struct {
	Name        string // a display name, never a path
	ContentType string // sniffed from the bytes
	Kind        string
	Size        int64
	SHA256      string
}

// FileIntake receives card files under the plan chat's rules (the workflow context; wired in cmd/ai-platform).
type FileIntake interface {
	// Limits are the attachment limits in use (per file, per card as per chat message, retention).
	Limits() domain.AttachmentLimits
	// Receive stores body as the card's new file (issueID, id): its type sniffed, at most MaxFileBytes, holding one
	// of the shared upload slots and room in the quota (*domain.AttachmentError). The caller calls release after its
	// row is committed (or it failed): until then the file's room in the quota stays reserved.
	Receive(ctx context.Context, userID, issueID, id, name string, body io.Reader) (f StoredFile, release func(), err error)
}

// FileStore holds the card files' bytes (<data>/artifacts/card-attachments/<card>/<id>).
type FileStore interface {
	Open(issueID, id string) (io.ReadSeekCloser, error)
	// Remove deletes a stored file or part file (missing: no error).
	Remove(issueID, name string) error
	// Walk visits every stored file and part file.
	Walk(fn func(issueID, name string, mod time.Time) error) error
}

// Attachment housekeeping.
const (
	orphanGrace = time.Hour // a file without a row (an upload being committed) is kept this long
	sweepBatch  = 500
	partSuffix  = ".part"
)

func (s *Service) attachmentsOn() error {
	if s.AttachmentRows == nil || s.Files == nil || s.Intake == nil {
		return ErrAttachmentsUnavailable
	}
	return nil
}

// AttachmentList is a card's attachments as the actor sees them.
type AttachmentList struct {
	Items     []domain.Attachment
	CanUpload bool
	// CanDelete reports per stored attachment id whether the actor may delete it (its uploader or a manager).
	CanDelete map[string]bool
	Names     map[string]string // uploader logins
	Limits    domain.AttachmentLimits
}

func mayDelete(acc projects.Access, a projects.Actor, f domain.Attachment) bool {
	return !f.Purged() && (acc.CanManageTracker() || f.UploadedBy == a.UserID && acc.CanEditIssues())
}

// Attachments is GET /api/issues/{key}/attachments: anyone who sees the project.
func (s *Service) Attachments(ctx context.Context, a projects.Actor, key string) (AttachmentList, error) {
	if err := s.attachmentsOn(); err != nil {
		return AttachmentList{}, err
	}
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return AttachmentList{}, err
	}
	items, err := s.AttachmentRows.IssueAttachments(ctx, i.ID)
	if err != nil {
		return AttachmentList{}, err
	}
	out := AttachmentList{Items: items, CanUpload: p.change(p.access.CanEditIssues()) == nil, CanDelete: map[string]bool{},
		Limits: s.Intake.Limits()}
	var ids []string
	for _, f := range items {
		out.CanDelete[f.ID] = p.change(mayDelete(p.access, a, f)) == nil
		ids = append(ids, f.UploadedBy)
	}
	if out.Names, err = s.People.Names(ctx, ids); err != nil {
		return AttachmentList{}, err
	}
	return out, nil
}

// UploadAttachment is POST /api/issues/{key}/attachments: a member who edits cards adds a file, within the card's
// limits (domain.AttachmentError).
func (s *Service) UploadAttachment(ctx context.Context, a projects.Actor, key, name string, body io.Reader) (domain.Attachment, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, err
	}
	lim := s.Intake.Limits()
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return domain.Attachment{}, err
	}
	if err := p.change(p.access.CanEditIssues()); err != nil {
		return domain.Attachment{}, err
	}
	live, err := s.AttachmentRows.IssueAttachments(ctx, i.ID)
	if err != nil {
		return domain.Attachment{}, err
	}
	if err := lim.CheckCard(live, 1); err != nil {
		return domain.Attachment{}, err
	}
	f := domain.Attachment{ID: s.NewID(), IssueID: i.ID, UploadedBy: a.UserID}
	stored, release, err := s.Intake.Receive(ctx, a.UserID, i.ID, f.ID, name, body)
	if err != nil {
		return domain.Attachment{}, err
	}
	defer release()
	f.Name, f.ContentType, f.Kind, f.Size, f.SHA256, f.CreatedAt = stored.Name, stored.ContentType, stored.Kind,
		stored.Size, stored.SHA256, s.Now()
	err = s.inTx(ctx, func(ctx context.Context) error {
		p, cur, err := s.issueByKey(ctx, a, key)
		if err != nil { // deleted meanwhile
			return err
		}
		if cur.ID != i.ID {
			return domain.ErrNotFound
		}
		if err := p.change(p.access.CanEditIssues()); err != nil { // switched to YouTrack during the upload
			return err
		}
		live, err := s.AttachmentRows.IssueAttachments(ctx, i.ID)
		if err != nil {
			return err
		}
		if err := lim.CheckCard(live, f.Size); err != nil {
			return err
		}
		if err := s.AttachmentRows.CreateAttachment(ctx, f); err != nil {
			return err
		}
		return s.audit(ctx, a, KindAttachmentUploaded, i.ProjectID, "issue:"+key, map[string]string{"attachment": f.ID,
			"name": f.Name, "size": strconv.FormatInt(f.Size, 10), "contentType": f.ContentType, "sha256": f.SHA256})
	})
	if err != nil {
		_ = s.Files.Remove(i.ID, f.ID)
		return domain.Attachment{}, err
	}
	return f, nil
}

// cardAttachment loads one of the card's attachments.
func (s *Service) cardAttachment(ctx context.Context, a projects.Actor, key, id string) (project, domain.Issue, domain.Attachment, error) {
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return project{}, domain.Issue{}, domain.Attachment{}, err
	}
	f, err := s.AttachmentRows.Attachment(ctx, id)
	if err != nil {
		return project{}, domain.Issue{}, domain.Attachment{}, err
	}
	if f.IssueID != i.ID {
		return project{}, domain.Issue{}, domain.Attachment{}, domain.ErrNotFound
	}
	return p, i, f, nil
}

// OpenAttachment is GET /api/issues/{key}/attachments/{id}: anyone who sees the project; a removed file is
// domain.ErrAttachmentPurged.
func (s *Service) OpenAttachment(ctx context.Context, a projects.Actor, key, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, nil, err
	}
	_, _, f, err := s.cardAttachment(ctx, a, key, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if f.Purged() {
		return domain.Attachment{}, nil, domain.ErrAttachmentPurged
	}
	r, err := s.Files.Open(f.IssueID, f.ID)
	if errors.Is(err, fs.ErrNotExist) { // the file went missing (a partial restore): it is gone, not an error
		return domain.Attachment{}, nil, domain.ErrAttachmentPurged
	}
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return f, r, nil
}

// DeleteAttachment is DELETE /api/issues/{key}/attachments/{id}: its uploader (a member) or a tracker manager. The
// file goes, the row stays marked deleted; deleting it again changes nothing.
func (s *Service) DeleteAttachment(ctx context.Context, a projects.Actor, key, id string) error {
	if err := s.attachmentsOn(); err != nil {
		return err
	}
	var f domain.Attachment
	removed := false
	err := s.inTx(ctx, func(ctx context.Context) error {
		removed = false
		p, i, cur, err := s.cardAttachment(ctx, a, key, id)
		if err != nil {
			return err
		}
		f = cur
		if f.Purged() {
			return p.change(true)
		}
		if err := p.change(mayDelete(p.access, a, f)); err != nil {
			return err
		}
		if n, err := s.AttachmentRows.PurgeAttachments(ctx, []string{f.ID}, domain.PurgeDeleted, s.Now()); err != nil || n == 0 {
			return err
		}
		removed = true
		return s.audit(ctx, a, KindAttachmentDeleted, i.ProjectID, "issue:"+key, map[string]string{"attachment": f.ID,
			"name": f.Name, "size": strconv.FormatInt(f.Size, 10), "sha256": f.SHA256})
	})
	if err != nil || !removed {
		return err
	}
	_ = s.Files.Remove(f.IssueID, f.ID) // best effort: the orphan sweep removes a file left behind
	return nil
}

// removeCardFiles deletes the files of a deleted card (best effort: the orphan sweep removes any left behind).
func (s *Service) removeCardFiles(issueID string, files []domain.Attachment) {
	if s.Files == nil {
		return
	}
	for _, f := range files {
		_ = s.Files.Remove(issueID, f.ID)
	}
}

// ---- the workflow's view (KIN-250: the card's task's planner and leak guard)

// LiveFiles lists the card's stored files, oldest first (none without attachments).
func (s *Service) LiveFiles(ctx context.Context, issueID string) ([]domain.Attachment, error) {
	if s.attachmentsOn() != nil {
		return nil, nil
	}
	all, err := s.AttachmentRows.IssueAttachments(ctx, issueID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, domain.Attachment.Purged), nil
}

// AllFiles lists every file the card carried, purged ones too (their digests guard the task's commits).
func (s *Service) AllFiles(ctx context.Context, issueID string) ([]domain.Attachment, error) {
	if s.attachmentsOn() != nil {
		return nil, nil
	}
	return s.AttachmentRows.IssueAttachments(ctx, issueID)
}

// OpenStoredFile opens a stored card file for delivery to a runner (the caller checked the runner's token and
// attempt); domain.ErrNotFound when there is none or it was purged.
func (s *Service) OpenStoredFile(ctx context.Context, id string) (domain.Attachment, io.ReadSeekCloser, error) {
	if err := s.attachmentsOn(); err != nil {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	f, err := s.AttachmentRows.Attachment(ctx, id)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	if f.Purged() {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	r, err := s.Files.Open(f.IssueID, f.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Attachment{}, nil, domain.ErrNotFound
	}
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return f, r, nil
}

// StoredFileBytes is the size of the stored card files (they count against the attachments quota).
func (s *Service) StoredFileBytes(ctx context.Context) (int64, error) {
	if s.AttachmentRows == nil {
		return 0, nil
	}
	return s.AttachmentRows.AttachmentBytes(ctx)
}

// ---- retention

// SweepAttachments removes the card files retention no longer keeps (the plan chat's rules, KIN-229/256): every
// file of a card whose task finished (COMPLETED/CANCELLED: the terminal grace; FAILED: the failed grace) or that sits
// in a done column without a running task (the terminal grace), files older than the maximum age, and stored files
// without a live row (a deleted card, an upload never committed) older than an hour. Rows stay, marked purged. It
// returns how many files it removed.
func (s *Service) SweepAttachments(ctx context.Context) (int, error) {
	if err := s.attachmentsOn(); err != nil {
		return 0, err
	}
	now := s.Now()
	lim := s.Intake.Limits()
	removed := 0
	var failed []error
	purge := func(c FileCard, files []domain.Attachment) {
		for _, f := range files {
			if err := s.Files.Remove(c.IssueID, f.ID); err != nil {
				failed = append(failed, err) // an orphan now: the walk retries it
				continue
			}
			removed++
		}
	}
	after := ""
	for {
		cards, err := s.AttachmentRows.CardsWithFiles(ctx, after, sweepBatch)
		if err != nil {
			return removed, err
		}
		for _, c := range cards {
			after = c.IssueID
			files, err := s.purgeCard(ctx, c, lim, now)
			if err != nil {
				if ctx.Err() != nil {
					return removed, err
				}
				failed = append(failed, err) // one card's failure does not hold up the others
				continue
			}
			purge(c, files)
		}
		if len(cards) < sweepBatch {
			break
		}
	}
	if lim.MaxAge > 0 {
		before := now.Add(-lim.MaxAge)
		for {
			old, err := s.AttachmentRows.ExpiredAttachments(ctx, before, sweepBatch)
			if err != nil {
				return removed, err
			}
			marked := 0
			seen := map[string]bool{}
			for _, f := range old {
				if seen[f.IssueID] {
					continue
				}
				seen[f.IssueID] = true
				files, err := s.purgeFiles(ctx, f.IssueID, domain.PurgeExpired, now, func(a domain.Attachment) bool {
					return a.CreatedAt.Before(before)
				}, func(context.Context) (bool, error) { return true, nil })
				if err != nil {
					return removed, err
				}
				marked += len(files)
				purge(FileCard{IssueID: f.IssueID}, files)
			}
			if len(old) < sweepBatch || marked == 0 {
				break
			}
		}
	}
	n, err := s.sweepOrphans(ctx, now)
	removed += n
	if err != nil {
		return removed, err
	}
	return removed, errors.Join(failed...)
}

// retention reads the card's task (none without a workflow) into the card's retention facts.
func (s *Service) retention(ctx context.Context, c FileCard) (domain.CardRetention, error) {
	r := domain.CardRetention{Done: c.Done, DoneSince: c.DoneSince}
	tasks, err := s.tasks(ctx, []string{c.IssueID})
	if err != nil {
		return r, err
	}
	if t, ok := tasks[c.IssueID]; ok {
		r.TaskState, r.TaskUpdatedAt = t.State, t.UpdatedAt
	}
	return r, nil
}

// purgeCard purges the card's files when retention says so, checking its task again in the purge's transaction.
func (s *Service) purgeCard(ctx context.Context, c FileCard, lim domain.AttachmentLimits, now time.Time) ([]domain.Attachment, error) {
	r, err := s.retention(ctx, c)
	if err != nil {
		return nil, err
	}
	cutoff, reason, ok := lim.PurgeCutoff(r, now)
	if !ok {
		return nil, nil
	}
	return s.purgeFiles(ctx, c.IssueID, reason, now, func(a domain.Attachment) bool { return !a.CreatedAt.After(cutoff) },
		func(ctx context.Context) (bool, error) { // the task may have been retried meanwhile
			r, err := s.retention(ctx, c)
			if err != nil {
				return false, err
			}
			_, again, ok := lim.PurgeCutoff(r, now)
			return ok && again == reason, nil
		})
}

// purgeFiles marks the card's stored files pick selects as purged for reason, in one audited transaction (the system
// acts) while check holds; it returns the files it marked.
func (s *Service) purgeFiles(ctx context.Context, issueID string, reason domain.PurgeReason, now time.Time,
	pick func(domain.Attachment) bool, check func(context.Context) (bool, error)) ([]domain.Attachment, error) {
	var out []domain.Attachment
	err := s.inTx(ctx, func(ctx context.Context) error {
		out = nil
		if ok, err := check(ctx); err != nil || !ok {
			return err
		}
		i, err := s.Repo.Issue(ctx, issueID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil // deleted: the rows cascade, the orphan sweep removes the files
		}
		if err != nil {
			return err
		}
		all, err := s.AttachmentRows.IssueAttachments(ctx, issueID)
		if err != nil {
			return err
		}
		var ids, names []string
		var size int64
		for _, f := range all {
			if !f.Purged() && pick(f) {
				out, ids, names, size = append(out, f), append(ids, f.ID), append(names, f.Name), size+f.Size
			}
		}
		if len(ids) == 0 {
			return nil
		}
		if _, err := s.AttachmentRows.PurgeAttachments(ctx, ids, reason, now); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindAttachmentsPurged,
			ProjectID: i.ProjectID, Subject: "issue:" + i.ID, Details: map[string]string{"reason": string(reason),
				"count": strconv.Itoa(len(ids)), "size": strconv.FormatInt(size, 10), "attachments": strings.Join(ids, ","),
				"names": cut(strings.Join(names, ", "), 1000)}})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// sweepOrphans removes stored files older than orphanGrace without a live row (their card was deleted, an upload
// never committed, the row was purged but the file stayed) and stale part files.
func (s *Service) sweepOrphans(ctx context.Context, now time.Time) (int, error) {
	type file struct{ issue, name string }
	var batch []file
	removed := 0
	var failed []error
	flush := func() error {
		ids := make([]string, 0, len(batch))
		for _, f := range batch {
			ids = append(ids, f.name)
		}
		live, err := s.AttachmentRows.LiveAttachmentIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, f := range batch {
			if live[f.name] && !strings.HasSuffix(f.name, partSuffix) {
				continue
			}
			if err := s.Files.Remove(f.issue, f.name); err != nil {
				failed = append(failed, err)
				continue
			}
			removed++
		}
		batch = batch[:0]
		return nil
	}
	err := s.Files.Walk(func(issue, name string, mod time.Time) error {
		if now.Sub(mod) < orphanGrace {
			return nil
		}
		if batch = append(batch, file{issue, name}); len(batch) >= sweepBatch {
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

// cut bounds s to n bytes on a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}
