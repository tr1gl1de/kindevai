package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// The copy of a linked YouTrack project's issues (KIN-377). A local copy instead of reading on demand: a board needs
// every open issue at once to filter, search and count, YouTrack answers 100 of them per request, and no HTTP handler
// may call YouTrack. Run reads the changes of every project whose tracker is YouTrack, next to the intake and
// independent of it: whatever happens to the board, tagged issues still become tasks.

// Paging of the copy. One cycle reads at most boardMaxPages pages per project, so a large first reading neither holds
// the other projects up nor floods YouTrack; it goes on a tick later.
const (
	boardPageSize   = 100
	boardMaxPages   = 10
	boardIDPageSize = 500
	// boardMaxLookups bounds the single reads of one reconciliation; the rest follows in the next one.
	boardMaxLookups = 50
	boardTick       = 5 * time.Second
)

// BoardQuery selects a page of a project's issues, the newest change first.
type BoardQuery struct {
	ShortName  string
	StateField string // the field whose value is the issue's state; "": the source finds it
	Since      int64  // Unix ms; the answer may go further back; 0: no bound
	Skip, Top  int
}

// BoardIssueSource reads what a board shows from YouTrack. ErrYouTrackProjectMissing when YouTrack does not know the project.
type BoardIssueSource interface {
	// BoardSchema returns the columns: the agile board's, the state field's values, or none (domain.BoardFromIssues)
	// when the token may read neither.
	BoardSchema(ctx context.Context, baseURL string, token domain.Secret, shortName string) (domain.BoardSchema, error)
	BoardIssues(ctx context.Context, baseURL string, token domain.Secret, q BoardQuery) ([]domain.BoardIssue, error)
	// BoardIssue reads one issue; domain.ErrIssueNotFound when it is gone. An issue that moved comes with its new id.
	BoardIssue(ctx context.Context, baseURL string, token domain.Secret, issueID, stateField string) (domain.BoardIssue, error)
	// BoardIssueIDs returns a page of the readable ids of the project's issues, the newest change first, as BoardIssues.
	BoardIssueIDs(ctx context.Context, baseURL string, token domain.Secret, shortName string, skip, top int) ([]string, error)
}

// BoardStore keeps the copies. Every method runs on the caller's transaction (db.Conn).
type BoardStore interface {
	Bindings(ctx context.Context) ([]domain.Binding, error)
	IntakeSettings(ctx context.Context) (domain.IntakeSettings, error)

	// OpenBoard returns where the copy stands and starts one for a project that has none. domain.ErrNotFound when the
	// project is not linked to shortName (any more). Only SyncOnce may call it, before it reads the token: a copy that was
	// removed with its token must not be started again by an answer that is still on its way.
	OpenBoard(ctx context.Context, projectID, shortName string, at time.Time) (domain.BoardSync, error)
	// SaveBoardSync updates it; domain.ErrNotFound when the copy was removed meanwhile (unlinked, another token).
	SaveBoardSync(ctx context.Context, b domain.BoardSync) error
	// PutBoardIssues inserts or replaces issues and returns how many of them are new or different.
	PutBoardIssues(ctx context.Context, projectID string, issues []domain.BoardIssue) (int, error)
	DeleteBoardIssues(ctx context.Context, projectID string, ids []string) (int, error)
	BoardIssueIDs(ctx context.Context, projectID string) ([]string, error)
	// TrimBoardIssues keeps the limit most recently changed issues and returns how many went.
	TrimBoardIssues(ctx context.Context, projectID string, limit int) (int, error)
	// DeleteBoard removes a project's copy and its state; ok is false when there was none.
	DeleteBoard(ctx context.Context, projectID string) (ok bool, err error)
}

// IssueBoard keeps the copies up to date.
type IssueBoard struct {
	Integrations *Service
	Store        BoardStore
	Source       BoardIssueSource
	Health       Health
	PageSize     int           // default 100
	MaxPages     int           // pages per project and cycle, default 10
	MaxIssues    int           // issues kept per project, default domain.MaxBoardIssues
	Tick         time.Duration // how often Run looks for due boards, default 5s
}

func (b *IssueBoard) now() time.Time { return b.Integrations.Now().UTC() }

func (b *IssueBoard) logger() *slog.Logger { return b.Integrations.logger() }

func (b *IssueBoard) pageSize() int {
	if b.PageSize > 0 {
		return b.PageSize
	}
	return boardPageSize
}

func (b *IssueBoard) maxIssues() int {
	if b.MaxIssues > 0 {
		return b.MaxIssues
	}
	return domain.MaxBoardIssues
}

func (b *IssueBoard) maxPages() int {
	if b.MaxPages > 0 {
		return b.MaxPages
	}
	return boardMaxPages
}

// Run keeps the copies up to date until ctx ends.
func (b *IssueBoard) Run(ctx context.Context) {
	tick := b.Tick
	if tick <= 0 {
		tick = boardTick
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if err := b.SyncOnce(ctx); err != nil && ctx.Err() == nil {
			b.logger().Warn("youtrack board sync", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SyncOnce reads every due board once. What YouTrack refuses is a state of that board, not an error; an error is the
// panel's own. Copies of projects that moved to the built-in board are removed.
func (b *IssueBoard) SyncOnce(ctx context.Context) error {
	bindings, err := b.Store.Bindings(ctx)
	if err != nil || len(bindings) == 0 {
		return err
	}
	active := bindings[:0]
	for _, x := range bindings {
		ok, err := b.Integrations.usesYouTrack(ctx, x.ProjectID)
		if err != nil {
			return err
		}
		if ok {
			active = append(active, x)
			continue
		}
		if _, err := b.Store.DeleteBoard(ctx, x.ProjectID); err != nil {
			return err
		}
	}
	if len(active) == 0 {
		return nil
	}
	if _, err := b.Integrations.YouTrackSettings(ctx); notConnected(err) {
		return nil
	} else if err != nil {
		return err
	}
	intake, err := b.Store.IntakeSettings(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, x := range active {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st, err := b.Store.OpenBoard(ctx, x.ProjectID, x.ShortName, b.now())
		if errors.Is(err, domain.ErrNotFound) {
			continue // unlinked meanwhile
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !st.Due(b.now(), intake.PollInterval) || !b.Health.Allow(AdapterYouTrack) {
			continue
		}
		// After OpenBoard: a token changed from here on removes the copy, so nothing read with the old one is stored.
		settings, err := b.Integrations.YouTrackSettings(ctx)
		if notConnected(err) {
			return errors.Join(errs...)
		}
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if err := b.syncBoard(ctx, settings, st, intake.PollInterval); err != nil && !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func notConnected(err error) bool {
	return errors.Is(err, domain.ErrNotConfigured) || errors.Is(err, domain.ErrSecretNotSet)
}

// syncBoard makes one attempt at a board and stores its outcome.
func (b *IssueBoard) syncBoard(ctx context.Context, settings YouTrackSettings, st domain.BoardSync, interval time.Duration) error {
	err := b.read(ctx, settings, &st)
	if ctx.Err() != nil {
		return nil // shutting down: what was read is stored, the pass goes on after the restart
	}
	var remote *sourceError
	switch {
	case err == nil:
		st.Succeeded(b.now())
	case errors.As(err, &remote):
		before := st.Problem
		st.Failed(boardProblem(remote.err), b.now(), b.now().Add(NextPoll(interval, st.Failures+1, remote.err)))
		if st.Problem != before {
			b.logger().Warn("youtrack board not read", "project", st.ProjectID, "youtrackProject", st.ShortName, "problem", st.Problem, "err", remote.err)
		}
	default:
		return err
	}
	return b.Store.SaveBoardSync(ctx, st)
}

// sourceError marks a failure of YouTrack, as opposed to one of the panel's storage.
type sourceError struct{ err error }

func (e *sourceError) Error() string { return e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

func boardProblem(err error) domain.BoardProblem {
	var se *StatusError
	switch {
	case errors.Is(err, ErrYouTrackProjectMissing), errors.Is(err, domain.ErrIssueNotFound):
		return domain.ProblemProjectMissing
	case errors.As(err, &se):
		switch {
		case se.Status == http.StatusUnauthorized || se.Status == http.StatusForbidden:
			return domain.ProblemUnauthorized
		case se.Status == http.StatusTooManyRequests:
			return domain.ProblemRateLimited
		case se.Permanent():
			return domain.ProblemBadResponse
		}
		return domain.ProblemUnreachable
	case errors.Is(err, ErrYouTrackResponse):
		return domain.ProblemBadResponse
	}
	return domain.ProblemUnreachable
}

func (b *IssueBoard) read(ctx context.Context, settings YouTrackSettings, st *domain.BoardSync) error {
	if st.SchemaDue(b.now()) {
		s, err := b.Source.BoardSchema(ctx, settings.BaseURL, settings.Token, st.ShortName)
		if err != nil {
			return &sourceError{err}
		}
		st.UseSchema(s.Normalize(), b.now())
		if err := b.Store.SaveBoardSync(ctx, *st); err != nil {
			return err
		}
	}
	for range b.maxPages() {
		done, err := b.readPage(ctx, settings, st)
		if err != nil {
			return err
		}
		if !done {
			continue
		}
		if st.ReconciledAt == nil || b.now().Sub(*st.ReconciledAt) >= domain.BoardReconcileEvery {
			return b.reconcile(ctx, settings, st)
		}
		return nil
	}
	return nil // the pass goes on at the next tick
}

// readPage reads the next page of the pass and stores it together with the pass's progress.
func (b *IssueBoard) readPage(ctx context.Context, settings YouTrackSettings, st *domain.BoardSync) (done bool, err error) {
	page, err := b.Source.BoardIssues(ctx, settings.BaseURL, settings.Token, BoardQuery{ShortName: st.ShortName,
		StateField: st.Schema.Field, Since: st.Cursor, Skip: st.PassSkip, Top: b.pageSize()})
	if err != nil {
		return false, &sourceError{err}
	}
	next := *st
	done = next.Advance(page, len(page) >= b.pageSize(), b.maxIssues(), b.now())
	err = b.Integrations.inTx(ctx, func(ctx context.Context) error {
		// First: it refuses a board whose link is gone, so nothing of it is stored after the link was removed.
		if err := b.Store.SaveBoardSync(ctx, next); err != nil {
			return err
		}
		changed, err := b.Store.PutBoardIssues(ctx, st.ProjectID, b.own(st.ShortName, page))
		if err != nil {
			return err
		}
		if done {
			n, err := b.Store.TrimBoardIssues(ctx, st.ProjectID, b.maxIssues())
			if err != nil {
				return err
			}
			changed += n
			next.Truncated = next.Truncated || n > 0
		}
		if changed == 0 && !done {
			return nil
		}
		if changed > 0 {
			next.Version++
		}
		return b.Store.SaveBoardSync(ctx, next)
	})
	if err != nil {
		return false, err
	}
	*st = next
	return done, nil
}

// own keeps the issues that belong to the project, with bounded texts.
func (b *IssueBoard) own(shortName string, page []domain.BoardIssue) []domain.BoardIssue {
	out := make([]domain.BoardIssue, 0, len(page))
	for _, i := range page {
		if n, ok := i.Of(shortName); ok {
			out = append(out, n)
		}
	}
	return out
}

// reconcile compares the ids: a deleted or moved issue is never among the changes. The ids are read in the order and up to
// the limit of the copy. An id missing from them is asked for by itself, so an issue that only slipped between two pages
// stays; when YouTrack has more than the copy may keep, it is simply outside of it.
func (b *IssueBoard) reconcile(ctx context.Context, settings YouTrackSettings, st *domain.BoardSync) error {
	remote := map[string]bool{}
	for skip := 0; skip < b.maxIssues(); skip += boardIDPageSize {
		top := min(boardIDPageSize, b.maxIssues()-skip)
		ids, err := b.Source.BoardIssueIDs(ctx, settings.BaseURL, settings.Token, st.ShortName, skip, top)
		if err != nil {
			return &sourceError{err}
		}
		for _, id := range ids {
			remote[id] = true
		}
		if len(ids) < top {
			break
		}
	}
	local, err := b.Store.BoardIssueIDs(ctx, st.ProjectID)
	if err != nil {
		return err
	}
	var ask, gone []string
	have := make(map[string]bool, len(local))
	for _, id := range local {
		have[id] = true
		switch {
		case remote[id]:
		case st.Truncated:
			gone = append(gone, id)
		default:
			ask = append(ask, id)
		}
	}
	for id := range remote {
		if !have[id] {
			ask = append(ask, id)
		}
	}
	complete := len(ask) <= boardMaxLookups
	if !complete {
		ask = ask[:boardMaxLookups]
	}
	var put []domain.BoardIssue
	for _, id := range ask {
		i, err := b.Source.BoardIssue(ctx, settings.BaseURL, settings.Token, id, st.Schema.Field)
		if err != nil && !errors.Is(err, domain.ErrIssueNotFound) {
			return &sourceError{err}
		}
		if n, ok := i.Of(st.ShortName); err == nil && ok && n.ID == id {
			put = append(put, n)
		} else {
			gone = append(gone, id)
		}
	}
	next := *st
	if complete {
		now := b.now()
		next.ReconciledAt = &now
	}
	err = b.Integrations.inTx(ctx, func(ctx context.Context) error {
		if err := b.Store.SaveBoardSync(ctx, next); err != nil {
			return err
		}
		changed, err := b.Store.PutBoardIssues(ctx, st.ProjectID, put)
		if err != nil {
			return err
		}
		n, err := b.Store.DeleteBoardIssues(ctx, st.ProjectID, gone)
		if err != nil || changed+n == 0 {
			return err
		}
		next.Version++
		return b.Store.SaveBoardSync(ctx, next)
	})
	if err != nil {
		return err
	}
	*st = next
	return nil
}
