package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Agent artifacts (KIN-131, KB KIN-A-29 §1). A runner uploads the files an attempt returned (POST /runner/outputs,
// authorized by a token bound to the runner and the attempt) while the attempt is still current; they are typed by
// their bytes, bounded per file, per attempt and by the installation's quota, and stored with their task. Every
// member of the task's project lists and downloads them; the Owner deletes one. Rows go with their task; the sweep
// removes files without a row and, with a retention, artifacts older than it. A project file (projectfiles.go) is an
// artifact without a task: same store, limits, quota, retention and sweep.

// ArtifactRepository stores artifact rows on the caller's transaction.
type ArtifactRepository interface {
	CreateArtifact(ctx context.Context, a *domain.Artifact) error                     // domain.ErrConflict: the name is taken in the attempt
	AgentArtifact(ctx context.Context, id string) (domain.Artifact, error)            // domain.ErrNotFound
	TaskAgentArtifacts(ctx context.Context, taskID string) ([]domain.Artifact, error) // newest first
	// ProjectFiles are the project's artifacts without a task, newest first.
	ProjectFiles(ctx context.Context, projectID string) ([]domain.Artifact, error)
	AttemptArtifacts(ctx context.Context, stepID string, fence int64) ([]domain.Artifact, error)
	DeleteArtifact(ctx context.Context, id string) error
	// ArtifactUsage is the size and count of every stored artifact.
	ArtifactUsage(ctx context.Context) (bytes, files int64, err error)
	ArtifactsBefore(ctx context.Context, before time.Time, limit int) ([]domain.Artifact, error)
	ArtifactIDs(ctx context.Context, ids []string) (map[string]bool, error)
}

// ErrArtifactsUnavailable: agent artifacts are not configured in this process.
var ErrArtifactsUnavailable = errors.New("workflow: agent artifacts not configured")

// Audit event kinds of agent artifacts.
const (
	KindArtifactStored     = "artifact.stored"
	KindArtifactDeleted    = "artifact.deleted"
	KindArtifactDownloaded = "artifact.downloaded"
)

// Artifact upload housekeeping: uploads received at once (MaxConcurrentArtifactUploads, MaxRunnerArtifactUploads of
// one runner) on the small Control Plane box.
const (
	MaxConcurrentArtifactUploads = 4
	MaxRunnerArtifactUploads     = 2
)

// ArtifactAttempt is what a runner's upload token grants: the runner's attempt (Step, Fence).
type ArtifactAttempt struct {
	Runner string
	Step   string
	Fence  int64
}

// ArtifactManifest is the runner's description of one file: its name (untrusted), size and hex SHA-256.
type ArtifactManifest struct {
	Name   string
	Size   int64
	SHA256 string
}

// ArtifactGate bounds the artifact uploads in progress and keeps room in the quota for each (its declared size).
type ArtifactGate struct {
	mu       sync.Mutex
	uploads  int
	reserved int64
	byRunner map[string]int
}

// NewArtifactGate returns an idle gate.
func NewArtifactGate() *ArtifactGate { return &ArtifactGate{byRunner: map[string]int{}} }

func (s *Service) artifactsOn() error {
	if s.Artifacts == nil || s.ArtifactFiles == nil || s.ArtifactUploads == nil {
		return ErrArtifactsUnavailable
	}
	return nil
}

func (s *Service) artifactLimits() domain.ArtifactLimits {
	if s.ArtifactLimits == (domain.ArtifactLimits{}) {
		return domain.DefaultArtifactLimits()
	}
	return s.ArtifactLimits
}

// ArtifactLimitsInUse are the artifact limits this process applies.
func (s *Service) ArtifactLimitsInUse() domain.ArtifactLimits { return s.artifactLimits() }

// reserve takes a place and the room for size, and says how much room is taken with it. ok false: too many uploads.
func (g *ArtifactGate) reserve(runner string, size int64) (reserved int64, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.uploads >= MaxConcurrentArtifactUploads || g.byRunner[runner] >= MaxRunnerArtifactUploads {
		return 0, false
	}
	g.uploads++
	g.byRunner[runner]++
	g.reserved += size
	return g.reserved, true
}

func (g *ArtifactGate) release(runner string, size int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.uploads--
	if g.byRunner[runner]--; g.byRunner[runner] <= 0 {
		delete(g.byRunner, runner)
	}
	g.reserved -= size
}

// reserveArtifact reads the usage without the gate's lock: a report stores its files inside a transaction, which holds
// the only database connection, so whoever waited for that connection with the lock held would never get it (KIN-701).
// The room is taken before the usage is read, so two uploads cannot both take the last of the quota.
func (s *Service) reserveArtifact(ctx context.Context, runner string, size int64, lim domain.ArtifactLimits) (func(), error) {
	g := s.ArtifactUploads
	reserved, ok := g.reserve(runner, size)
	if !ok {
		return nil, &domain.ArtifactError{Code: domain.ArtifactUploadBusy}
	}
	release := func() { g.release(runner, size) }
	if lim.Quota > 0 {
		used, _, err := s.Artifacts.ArtifactUsage(ctx)
		if err == nil && used+reserved > lim.Quota {
			err = &domain.ArtifactError{Code: domain.ArtifactQuotaExceeded, Limit: lim.Quota}
		}
		if err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

// artifactOwner resolves the attempt a runner uploads for: its task and (a plan chat turn) the message it answers.
// domain.ErrStaleFence unless the runner still holds the attempt.
func (s *Service) artifactOwner(ctx context.Context, at ArtifactAttempt) (taskID, messageID string, err error) {
	if id, ok := domain.PlanningRunID(at.Step); ok {
		if s.Planning == nil {
			return "", "", domain.ErrNotFound
		}
		run, err := s.Planning.PlanningRun(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			return "", "", fmt.Errorf("planning run %s: %w", id, domain.ErrStaleFence)
		}
		if err != nil {
			return "", "", err
		}
		if err := run.Check(at.Runner, at.Fence); err != nil {
			return "", "", err
		}
		if run.Kind == domain.PlanningKindDiscussion {
			messageID = run.MessageID
		}
		return run.TaskID, messageID, nil
	}
	e, err := s.Repo.ExecutionByStep(ctx, at.Step)
	if errors.Is(err, domain.ErrNotFound) {
		return "", "", fmt.Errorf("step %s: %w", at.Step, domain.ErrStaleFence)
	}
	if err != nil {
		return "", "", err
	}
	if err := e.CheckHolder(at.Step, at.Runner, at.Fence); err != nil {
		return "", "", err
	}
	return e.TaskID, "", nil
}

// CheckArtifactAttempt fails (domain.ErrStaleFence) unless the runner still holds the attempt (read only).
func (s *Service) CheckArtifactAttempt(ctx context.Context, at ArtifactAttempt) error {
	_, _, err := s.artifactOwner(ctx, at)
	return err
}

// StoreArtifact stores one file an attempt returned. The attempt must be current (domain.ErrStaleFence: nothing is
// stored); the manifest's size and SHA-256 must match the bytes received; the limits refuse with
// *domain.ArtifactError (quota_exceeded, file_too_large, attempt_too_large, too_many_files, checksum_mismatch, …).
func (s *Service) StoreArtifact(ctx context.Context, at ArtifactAttempt, m ArtifactManifest, body io.Reader) (domain.Artifact, error) {
	return s.storeArtifact(ctx, at, m, body, func(ctx context.Context) (artifactPlace, error) {
		taskID, msg, err := s.artifactOwner(ctx, at)
		if err != nil {
			return artifactPlace{}, err
		}
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return artifactPlace{}, err
		}
		return artifactPlace{project: t.ProjectID, task: t.ID, message: msg}, nil
	})
}

// artifactPlace is where an attempt's artifacts belong: a project and, for a task's attempt, the task and the plan
// chat message it answers.
type artifactPlace struct{ project, task, message string }

// storeArtifact receives, checks and stores one file of an attempt. place says where it belongs while the attempt is
// current (domain.ErrStaleFence otherwise); it is asked before the body is read and again in the transaction that
// stores the row.
func (s *Service) storeArtifact(ctx context.Context, at ArtifactAttempt, m ArtifactManifest, body io.Reader,
	place func(context.Context) (artifactPlace, error)) (domain.Artifact, error) {
	if err := s.artifactsOn(); err != nil {
		return domain.Artifact{}, err
	}
	if err := domain.ValidArtifactManifest(m.Size, m.SHA256); err != nil {
		return domain.Artifact{}, err
	}
	lim := s.artifactLimits()
	at0, err := place(ctx)
	if err != nil {
		return domain.Artifact{}, err
	}
	stored, err := s.Artifacts.AttemptArtifacts(ctx, at.Step, at.Fence)
	if err != nil {
		return domain.Artifact{}, err
	}
	if a, ok := domain.StoredArtifact(stored, m.Name, m.Size, m.SHA256); ok {
		return a, nil // a re-upload (KIN-132): the body is not read, nothing is stored or announced again
	}
	if err := lim.CheckAttempt(stored, m.Size); err != nil {
		return domain.Artifact{}, err
	}
	release, err := s.reserveArtifact(ctx, at.Runner, m.Size, lim)
	if err != nil {
		return domain.Artifact{}, err
	}
	defer release()

	head := make([]byte, domain.SniffBytes)
	n, err := io.ReadFull(io.LimitReader(body, m.Size), head)
	complete := errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || int64(n) == m.Size
	if err != nil && !complete {
		return domain.Artifact{}, fmt.Errorf("receiving the artifact: %w", err)
	}
	head = head[:n]
	ct, kind, err := domain.SniffArtifact(domain.AttachmentName(m.Name), head, complete)
	if err != nil {
		return domain.Artifact{}, err
	}
	a := domain.Artifact{ID: s.NewID(), ProjectID: at0.project, TaskID: at0.task, StepID: at.Step, Fence: at.Fence, RunnerID: at.Runner,
		Kind: kind, ContentType: ct, CreatedAt: s.now()}
	size, sum, err := s.ArtifactFiles.Write(ctx, a.Dir(), a.ID, io.MultiReader(bytes.NewReader(head), body), m.Size)
	if errors.Is(err, ErrFileTooLarge) {
		return domain.Artifact{}, &domain.ArtifactError{Code: domain.ArtifactChecksum}
	}
	if err != nil {
		return domain.Artifact{}, err
	}
	if size != m.Size || sum != m.SHA256 {
		_ = s.ArtifactFiles.Remove(a.Dir(), a.ID)
		return domain.Artifact{}, &domain.ArtifactError{Code: domain.ArtifactChecksum}
	}
	a.Size, a.SHA256 = size, sum
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		now, err := place(ctx)
		if err != nil {
			return err
		}
		if now.project != at0.project || now.task != at0.task {
			return domain.ErrStaleFence
		}
		a.MessageID = now.message
		stored, err := s.Artifacts.AttemptArtifacts(ctx, at.Step, at.Fence)
		if err != nil {
			return err
		}
		if err := lim.CheckAttempt(stored, a.Size); err != nil {
			return err
		}
		taken := make(map[string]bool, len(stored))
		for _, o := range stored {
			taken[o.Name] = true
		}
		a.Name = domain.UniqueArtifactName(m.Name, taken)
		if err := s.Artifacts.CreateArtifact(ctx, &a); err != nil {
			return err
		}
		if err := s.record(ctx, artifactEntry(auditapp.Runner(at.Runner, at.Runner), KindArtifactStored, a)); err != nil {
			return err
		}
		if a.TaskID == "" {
			return nil
		}
		// KIN-132/KIN-144: the "artifact returned" notice, once per stored file (the notifier groups a task's events).
		return s.ArtifactsReturned(ctx, a.TaskID, a.ID, []string{a.Name}, []string{a.ID})
	})
	if err != nil {
		_ = s.ArtifactFiles.Remove(a.Dir(), a.ID)
		return domain.Artifact{}, err
	}
	return a, nil
}

// artifactEntry is the audit entry of an artifact: about its task or, for a project file, its project.
func artifactEntry(by auditapp.Actor, kind string, a domain.Artifact) auditapp.Entry {
	subject := "task:" + a.TaskID
	if a.TaskID == "" {
		subject = "project:" + a.ProjectID
	}
	return auditapp.Entry{Actor: by, Kind: kind, ProjectID: a.ProjectID, Subject: subject, Details: artifactDetails(a)}
}

func artifactDetails(a domain.Artifact) map[string]string {
	return map[string]string{"artifact": a.ID, "name": a.Name, "size": strconv.FormatInt(a.Size, 10),
		"sha256": a.SHA256, "kind": string(a.Kind), "step": a.StepID, "fence": strconv.FormatInt(a.Fence, 10)}
}

// artifactTask returns the task when p sees it (domain.ErrNotFound otherwise).
func (s *Service) artifactTask(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return t, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return t, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return t, domain.ErrNotFound
	}
	return t, nil
}

// TaskArtifacts lists the task's artifacts, newest first, to any member of its project (domain.ErrNotFound for a
// task p does not see; none when artifacts are off).
func (s *Service) TaskArtifacts(ctx context.Context, p auth.Principal, taskID string) ([]domain.Artifact, error) {
	t, err := s.artifactTask(ctx, p, taskID)
	if err != nil {
		return nil, err
	}
	return s.taskArtifacts(ctx, t.ID)
}

func (s *Service) taskArtifacts(ctx context.Context, taskID string) ([]domain.Artifact, error) {
	if s.artifactsOn() != nil {
		return nil, nil
	}
	return s.Artifacts.TaskAgentArtifacts(ctx, taskID)
}

// answerArtifacts maps the task's plan chat answers to the artifacts of the turn that produced them.
func (s *Service) answerArtifacts(ctx context.Context, taskID string, msgs []domain.DiscussionMessage) (map[string][]domain.Artifact, error) {
	all, err := s.taskArtifacts(ctx, taskID)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	byStep := map[string][]domain.Artifact{}
	for i := len(all) - 1; i >= 0; i-- { // oldest first within a message
		byStep[all[i].StepID] = append(byStep[all[i].StepID], all[i])
	}
	out := map[string][]domain.Artifact{}
	for _, m := range msgs {
		if m.Role != domain.RoleAssistant || m.RunID == "" {
			continue
		}
		if list := byStep[domain.PlanningStepPrefix+m.RunID]; len(list) > 0 {
			out[m.ID] = list
		}
	}
	return out, nil
}

// ArtifactClient is a program that gets artifacts with a person's MCP token.
type ArtifactClient struct {
	ID, Name string // the token's
	Via      string // how: each way is a download of its own in the audit
}

// ArtifactDownload is an artifact opened for download: its file, and what RecordArtifactDownload audits.
type ArtifactDownload struct {
	Artifact domain.Artifact
	File     AttachmentReader
	// Client is the program of the person the file goes to (KIN-706); zero: the panel.
	Client ArtifactClient
	// SentName and SentTag (its ETag) are of what File holds when that is not the stored file as it is: a masked one.
	SentName, SentTag string
	by                auth.Principal
}

// OpenArtifact opens an artifact for any member of its task's project (domain.ErrNotFound otherwise). Opening is
// not a download: the caller records one with RecordArtifactDownload once it knows its response sends the file
// (KIN-198), and closes File.
func (s *Service) OpenArtifact(ctx context.Context, p auth.Principal, taskID, id string) (ArtifactDownload, error) {
	if err := s.artifactsOn(); err != nil {
		return ArtifactDownload{}, err
	}
	t, err := s.artifactTask(ctx, p, taskID)
	if err != nil {
		return ArtifactDownload{}, err
	}
	a, err := s.Artifacts.AgentArtifact(ctx, id)
	if err != nil {
		return ArtifactDownload{}, err
	}
	if a.TaskID != t.ID {
		return ArtifactDownload{}, domain.ErrNotFound
	}
	return s.openArtifact(p, a)
}

func (s *Service) openArtifact(p auth.Principal, a domain.Artifact) (ArtifactDownload, error) {
	f, err := s.ArtifactFiles.Open(a.Dir(), a.ID)
	if err != nil {
		return ArtifactDownload{}, err
	}
	return ArtifactDownload{Artifact: a, File: f, by: p}, nil
}

// ArtifactResumeWindow is how long a range of an artifact counts as part of the same user's audited download of it.
const ArtifactResumeWindow = time.Hour

// RecordArtifactDownload audits a download whose response is about to send the file (KIN-198): every whole file
// (partial false) is one artifact.downloaded entry; a range (partial true) is one too, unless the same user's
// download of the same artifact was audited within ArtifactResumeWindow, so a resumed or chunked download is not
// a flood of entries. A failed audit returns its error: the caller must not send the file then.
func (s *Service) RecordArtifactDownload(ctx context.Context, d ArtifactDownload, partial bool) error {
	now := s.Now()
	key := d.by.UserID + "\x00" + d.Artifact.ID + "\x00" + d.Client.ID + "\x00" + d.Client.Via
	if partial && s.ArtifactDownloads.recent(key, now) {
		return nil
	}
	entry := artifactEntry(auditapp.UserActor(d.by), KindArtifactDownloaded, d.Artifact)
	if d.Client != (ArtifactClient{}) {
		entry.Details["client"], entry.Details["client_id"], entry.Details["via"] = d.Client.Name, d.Client.ID, d.Client.Via
	}
	if err := s.record(ctx, entry); err != nil {
		return err
	}
	s.ArtifactDownloads.audited(key, now)
	return nil
}

// ArtifactDownloads remembers when each (user, artifact) download was last audited, for ArtifactResumeWindow.
// Entries past the window are dropped as new ones come, so it holds at most the downloads of the last window.
type ArtifactDownloads struct {
	mu   sync.Mutex
	last map[string]time.Time
	max  int // entries kept; past it the oldest go, so a busy hour costs bounded memory and CPU
}

// NewArtifactDownloads returns an empty download memory.
func NewArtifactDownloads() *ArtifactDownloads {
	return &ArtifactDownloads{last: map[string]time.Time{}, max: 4096}
}

func (d *ArtifactDownloads) recent(key string, now time.Time) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.last[key]
	return ok && now.Sub(at) < ArtifactResumeWindow && !now.Before(at)
}

func (d *ArtifactDownloads) audited(key string, now time.Time) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.last[key]; !ok && len(d.last) >= d.max {
		// Full: drop what is past the window, and the oldest entry if all are inside it. Forgetting one only means
		// that user's next range is audited again.
		oldest, first := "", time.Time{}
		for k, at := range d.last {
			if now.Sub(at) >= ArtifactResumeWindow || now.Before(at) {
				delete(d.last, k)
			} else if oldest == "" || at.Before(first) {
				oldest, first = k, at
			}
		}
		if len(d.last) >= d.max {
			delete(d.last, oldest)
		}
	}
	d.last[key] = now
}

// DeleteArtifact deletes an artifact: the platform Owner only (ErrForbidden; domain.ErrNotFound for a task p does
// not see).
func (s *Service) DeleteArtifact(ctx context.Context, p auth.Principal, taskID, id string) error {
	if err := s.artifactsOn(); err != nil {
		return err
	}
	var a domain.Artifact
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.artifactTask(ctx, p, taskID)
		if err != nil {
			return err
		}
		if a, err = s.Artifacts.AgentArtifact(ctx, id); err != nil {
			return err
		}
		if a.TaskID != t.ID {
			return domain.ErrNotFound
		}
		if !p.Owner {
			return ErrForbidden
		}
		if err := s.Artifacts.DeleteArtifact(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, artifactEntry(auditapp.UserActor(p), KindArtifactDeleted, a))
	})
	if err != nil {
		return err
	}
	_ = s.ArtifactFiles.Remove(a.Dir(), a.ID) // best effort: the orphan sweep removes a file left behind
	return nil
}

// ArtifactUsage is the stored artifacts' size and count and the quota (Storage Overview; zeros when off).
type ArtifactUsage struct {
	Bytes, Files, QuotaBytes int64
}

// ArtifactStorage reports the stored artifacts against the quota.
func (s *Service) ArtifactStorage(ctx context.Context) (ArtifactUsage, error) {
	if s.artifactsOn() != nil {
		return ArtifactUsage{}, nil
	}
	n, files, err := s.Artifacts.ArtifactUsage(ctx)
	if err != nil {
		return ArtifactUsage{}, err
	}
	return ArtifactUsage{Bytes: n, Files: files, QuotaBytes: s.artifactLimits().Quota}, nil
}

// SweepArtifacts removes artifacts older than ArtifactRetention (when set) and stored files without a row (their
// task or project was deleted, or an upload never committed) older than an hour. It returns how many files it removed.
func (s *Service) SweepArtifacts(ctx context.Context) (int, error) {
	if err := s.artifactsOn(); err != nil {
		return 0, err
	}
	if _, err := s.SweepShares(ctx); err != nil { // KIN-133: expired and consumed links
		return 0, err
	}
	now := s.now()
	removed := 0
	var failed []error
	if s.ArtifactRetention > 0 {
		for {
			old, err := s.Artifacts.ArtifactsBefore(ctx, now.Add(-s.ArtifactRetention), sweepBatch)
			if err != nil {
				return removed, err
			}
			for _, a := range old {
				if err := s.expireArtifact(ctx, a); err != nil {
					return removed, err
				}
				if err := s.ArtifactFiles.Remove(a.Dir(), a.ID); err != nil {
					failed = append(failed, err)
					continue
				}
				removed++
			}
			if len(old) < sweepBatch {
				break
			}
		}
	}
	type file struct{ dir, name string }
	var batch []file
	flush := func() error {
		ids := make([]string, 0, len(batch))
		for _, f := range batch {
			ids = append(ids, f.name)
		}
		known, err := s.Artifacts.ArtifactIDs(ctx, ids)
		if err != nil {
			return err
		}
		for _, f := range batch {
			if known[f.name] && !strings.HasSuffix(f.name, ".part") {
				continue
			}
			if err := s.ArtifactFiles.Remove(f.dir, f.name); err != nil {
				failed = append(failed, err)
				continue
			}
			removed++
		}
		batch = batch[:0]
		return nil
	}
	err := s.ArtifactFiles.Walk(func(dir, name string, mod time.Time) error {
		if now.Sub(mod) < orphanGrace {
			return nil
		}
		if batch = append(batch, file{dir, name}); len(batch) >= sweepBatch {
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

// expireArtifact deletes an artifact past the retention and records it (the system acts).
func (s *Service) expireArtifact(ctx context.Context, a domain.Artifact) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if _, err := s.Artifacts.AgentArtifact(ctx, a.ID); errors.Is(err, domain.ErrNotFound) {
			return nil // went with its task or project meanwhile
		} else if err != nil {
			return err
		}
		if err := s.Artifacts.DeleteArtifact(ctx, a.ID); err != nil {
			return err
		}
		e := artifactEntry(auditapp.System(), KindArtifactDeleted, a)
		e.Details["reason"] = "retention"
		return s.record(ctx, e)
	})
}
