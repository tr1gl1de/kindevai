package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Import of the open issues of the linked YouTrack project into the local board (KIN-252, RFC KB KIN-A-34 §9,
// §12-3). HTTP handlers only record what to do; YouTrack is read by the outbox handler HandleStep, one bounded step
// per message: a page of the preview, a few issues, a batch of links. Each step saves its progress with the next
// message in one transaction, so a restart or an outage continues where it stopped. YouTrack is never written to.

// TopicImport is the outbox topic of the import steps (adapter youtrack: its health and circuit apply).
const (
	TopicImport   = "youtrack.import"
	importAdapter = "youtrack"
)

// Step bounds.
const (
	importPage       = 100              // issues per preview step
	importOverlap    = 10               // issues a preview page repeats, so one closed meanwhile hides no other
	importBatch      = 10               // issues per import step
	importLinkBatch  = 100              // issues per link step
	importStepBudget = 10 * time.Second // an import step starts no further issue after this
	importSkippedTop = 50               // skipped issues listed by name
)

var (
	// ErrSourceNotConnected: YouTrack is not connected (no address or token).
	ErrSourceNotConnected = errors.New("import source is not connected")
	// ErrSourceRefused: YouTrack refuses the token or the request; retrying does not help.
	ErrSourceRefused = errors.New("import source refused the request")
	// ErrSourceIssueGone: the issue was deleted, moved to another project or is not readable.
	ErrSourceIssueGone = errors.New("source issue is gone")
	// ErrSourceIssueUnusable: the issue is too large to read.
	ErrSourceIssueUnusable = errors.New("source issue is unusable")

	// errImportStale: the import was cancelled or replaced while the step was reading YouTrack.
	errImportStale = errors.New("import step is stale")
)

// SourceIssue is an issue as read from YouTrack (untrusted text). OpenIssues fills ID, Key, State, Attachments and
// Restricted only.
type SourceIssue struct {
	ID              string // internal id
	Key             string // readable id
	State           string // "" = no state field
	Title           string
	Description     string
	Priority        string
	EstimateMinutes *int
	Tags            []string
	Attachments     int
	Restricted      bool // visible to some people only
	Resolved        bool
	Links           []SourceIssueLink
	Comments        []SourceComment // oldest first
	CommentsOmitted int             // older ones that were not read
}

// SourceIssueLink is a link of an issue to another one (internal id).
type SourceIssueLink struct {
	domain.SourceLink
	To string
}

// SourceComment is a comment of an issue.
type SourceComment struct {
	Author     string
	At         time.Time
	Body       string
	Restricted bool
}

// ImportSource reads YouTrack. LinkedProject is local; the other two call YouTrack, so they run only from HandleStep.
// Errors carry no credentials or response bodies.
type ImportSource interface {
	LinkedProjects
	// OpenIssues lists a page of the unresolved issues, oldest first: ErrSourceRefused, ErrSourceNotConnected or a
	// transient error.
	OpenIssues(ctx context.Context, p domain.ImportProject, skip, top int) ([]SourceIssue, error)
	// Issue reads an issue of the project with its newest maxComments comments; also ErrSourceIssueGone,
	// ErrSourceIssueUnusable.
	Issue(ctx context.Context, p domain.ImportProject, id string, maxComments int) (SourceIssue, error)
}

// ImportCounts sums an import's issues.
type ImportCounts struct {
	Status      map[domain.ImportItemStatus]int
	States      map[string]int // state name -> issues to import (or imported)
	Attachments int            // files of those issues: they stay in YouTrack
}

// ImportStore keeps imports and the sources of imported cards. Methods run on the caller's transaction.
type ImportStore interface {
	Import(ctx context.Context, id string) (domain.Import, error)               // domain.ErrNotFound
	ProjectImport(ctx context.Context, projectID string) (domain.Import, error) // domain.ErrNotFound
	ReplaceImport(ctx context.Context, i domain.Import) error
	SaveImport(ctx context.Context, i domain.Import) error
	// AddImportItems skips issues already listed and counts the new ones.
	AddImportItems(ctx context.Context, items []domain.ImportItem) (added int, err error)
	SaveImportItem(ctx context.Context, it domain.ImportItem) error
	PendingImportItems(ctx context.Context, importID string, limit int) ([]domain.ImportItem, error)
	LastImportPosition(ctx context.Context, importID string) (int, error)
	SkippedImportItems(ctx context.Context, importID string, limit int) ([]domain.ImportItem, error)
	ImportCounts(ctx context.Context, importID string) (ImportCounts, error)
	// IssueSources finds the already imported issues among the external ids, by external id.
	IssueSources(ctx context.Context, projectID, instance string, externalIDs []string) (map[string]domain.IssueSource, error)
	AddIssueSource(ctx context.Context, s domain.IssueSource) error // domain.ErrConflict
	// UnlinkedSources lists cards whose links were not added yet, also those of a cancelled import.
	UnlinkedSources(ctx context.Context, projectID, instance string, limit int) ([]domain.IssueSource, error)
	SourceLinked(ctx context.Context, s domain.IssueSource) error
}

// ImportOutbox queues the next step in the caller's transaction (messaging.Outbox).
type ImportOutbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// ImportRights tells whether an account still manages a project's tracker (Owner, project admin).
type ImportRights interface {
	CanManageTracker(ctx context.Context, projectID, userID string) (bool, error)
}

// Imports implements the import use cases on top of the board's Service.
type Imports struct {
	Board  *Service
	Store  ImportStore
	Source ImportSource
	Rights ImportRights
	Outbox ImportOutbox
}

// ImportStatus is GET /api/projects/{id}/tracker/import.
type ImportStatus struct {
	Available bool
	Reason    string // why not: not_local_tracker | not_linked | source_not_connected
	Source    domain.ImportProject
	Import    *domain.Import // the latest one
	Counts    ImportCounts
	States    []ImportStateView
	Skipped   []domain.ImportItem // the first importSkippedTop
}

// ImportStateView is a YouTrack state of the issues to import and the column it goes to.
type ImportStateView struct {
	Name     string
	Count    int
	ColumnID string
}

type importStep struct {
	ImportID string `json:"importId"`
	Step     int    `json:"step"`
}

// manage checks that the actor manages the project's tracker.
func (m *Imports) manage(ctx context.Context, a projects.Actor, projectID string) (project, error) {
	p, err := m.Board.open(ctx, a, projectID)
	if err != nil {
		return project{}, err
	}
	if !p.access.CanManageTracker() {
		return project{}, domain.ErrForbidden
	}
	return p, nil
}

// Status shows the latest import and whether a new one can start (Owner, project admin).
func (m *Imports) Status(ctx context.Context, a projects.Actor, projectID string) (ImportStatus, error) {
	p, err := m.manage(ctx, a, projectID)
	if err != nil {
		return ImportStatus{}, err
	}
	out := ImportStatus{Available: true}
	out.Source, err = m.Source.LinkedProject(ctx, projectID)
	switch {
	case p.settings.Provider != domain.ProviderLocal:
		out.Available, out.Reason = false, domain.ImportErrProvider
	case errors.Is(err, domain.ErrImportUnlinked):
		out.Available, out.Reason = false, "not_linked"
	case errors.Is(err, ErrSourceNotConnected):
		out.Available, out.Reason = false, domain.ImportErrNotConnected
	case err != nil:
		return ImportStatus{}, err
	}
	i, err := m.Store.ProjectImport(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return ImportStatus{}, err
	}
	out.Import = &i
	if out.Counts, err = m.Store.ImportCounts(ctx, i.ID); err != nil {
		return ImportStatus{}, err
	}
	if out.Skipped, err = m.Store.SkippedImportItems(ctx, i.ID, importSkippedTop); err != nil {
		return ImportStatus{}, err
	}
	cols, err := m.Board.Repo.Columns(ctx, projectID)
	if err != nil {
		return ImportStatus{}, err
	}
	for _, name := range slices.Sorted(maps.Keys(out.Counts.States)) {
		out.States = append(out.States, ImportStateView{Name: name, Count: out.Counts.States[name],
			ColumnID: importColumn(cols, i.StateColumns, name)})
	}
	return out, nil
}

// importColumn is the column of a state: the chosen one while it exists, else the suggestion.
func importColumn(cols []domain.Column, chosen map[string]string, state string) string {
	if id := chosen[state]; id != "" && containsColumn(cols, id) {
		return id
	}
	for _, c := range []domain.Category{domain.SuggestCategory(state), domain.CategoryBacklog, domain.CategoryTodo} {
		if col, ok := domain.FirstColumnOf(cols, c); ok {
			return col.ID
		}
	}
	if len(cols) == 0 {
		return ""
	}
	return cols[0].ID
}

// Preview starts listing the open issues; it replaces the project's previous import unless that one is running.
func (m *Imports) Preview(ctx context.Context, a projects.Actor, projectID string) (ImportStatus, error) {
	err := m.Board.inTx(ctx, func(ctx context.Context) error {
		p, err := m.manage(ctx, a, projectID)
		if err != nil {
			return err
		}
		src, err := m.source(ctx, p.settings)
		if err != nil {
			return err
		}
		if old, err := m.Store.ProjectImport(ctx, projectID); err == nil && old.Active() {
			return domain.ErrImportRunning
		} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		i := domain.NewImport(m.Board.NewID(), projectID, src, a.UserID, m.Board.Now())
		if err := m.Store.ReplaceImport(ctx, i); err != nil {
			return err
		}
		return m.enqueue(ctx, i)
	})
	if err != nil {
		return ImportStatus{}, err
	}
	return m.Status(ctx, a, projectID)
}

// source is the YouTrack project an import of the project may read now.
func (m *Imports) source(ctx context.Context, st domain.Settings) (domain.ImportProject, error) {
	if st.Provider != domain.ProviderLocal {
		return domain.ImportProject{}, domain.ErrNotLocalTracker
	}
	return m.Source.LinkedProject(ctx, st.ProjectID)
}

// Start imports the previewed issues (importID: the preview the person saw), or continues a failed import.
// stateColumns chooses the column of a state; states left out keep the suggestion.
func (m *Imports) Start(ctx context.Context, a projects.Actor, projectID, importID string, stateColumns map[string]string) (ImportStatus, error) {
	err := m.Board.inTx(ctx, func(ctx context.Context) error {
		p, err := m.manage(ctx, a, projectID)
		if err != nil {
			return err
		}
		src, err := m.source(ctx, p.settings)
		if err != nil {
			return err
		}
		i, err := m.Store.ProjectImport(ctx, projectID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrImportNotReady
		}
		if err != nil {
			return err
		}
		if i.ID != importID {
			return domain.ErrConflict // somebody started a new preview
		}
		if i.Source != src {
			return domain.ErrImportNotReady // linked to another YouTrack project since: preview again
		}
		columns, err := m.stateColumns(ctx, i, stateColumns)
		if err != nil {
			return err
		}
		if err := i.Start(columns, m.Board.Now()); err != nil {
			return err
		}
		i.RequestedBy = a.UserID
		if err := m.Store.SaveImport(ctx, i); err != nil {
			return err
		}
		if err := m.enqueue(ctx, i); err != nil {
			return err
		}
		return m.Board.audit(ctx, a, KindImportStarted, projectID, "project:"+projectID,
			map[string]string{"source": src.Key})
	})
	if err != nil {
		return ImportStatus{}, err
	}
	return m.Status(ctx, a, projectID)
}

// stateColumns is the full mapping of the previewed states, validated; nil keeps the saved one (a continued import).
func (m *Imports) stateColumns(ctx context.Context, i domain.Import, chosen map[string]string) (map[string]string, error) {
	if chosen == nil && i.State == domain.ImportFailed {
		return nil, nil
	}
	cols, err := m.Board.Repo.Columns(ctx, i.ProjectID)
	if err != nil {
		return nil, err
	}
	for _, id := range chosen {
		if !containsColumn(cols, id) {
			return nil, &domain.ValidationError{Field: "stateColumns", Code: "column_unknown"}
		}
	}
	counts, err := m.Store.ImportCounts(ctx, i.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(counts.States))
	for name := range counts.States {
		out[name] = importColumn(cols, chosen, name)
	}
	return out, nil
}

// Cancel stops a running preview or import; the cards already created stay.
func (m *Imports) Cancel(ctx context.Context, a projects.Actor, projectID string) (ImportStatus, error) {
	err := m.Board.inTx(ctx, func(ctx context.Context) error {
		if _, err := m.manage(ctx, a, projectID); err != nil {
			return err
		}
		i, err := m.Store.ProjectImport(ctx, projectID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrImportNotRunning
		}
		if err != nil {
			return err
		}
		if err := i.Cancel(m.Board.Now()); err != nil {
			return err
		}
		if err := m.Store.SaveImport(ctx, i); err != nil {
			return err
		}
		details, err := m.auditDetails(ctx, i)
		if err != nil {
			return err
		}
		return m.Board.audit(ctx, a, KindImportCancelled, projectID, "project:"+projectID, details)
	})
	if err != nil {
		return ImportStatus{}, err
	}
	return m.Status(ctx, a, projectID)
}

func (m *Imports) auditDetails(ctx context.Context, i domain.Import) (map[string]string, error) {
	c, err := m.Store.ImportCounts(ctx, i.ID)
	if err != nil {
		return nil, err
	}
	d := map[string]string{"source": i.Source.Key, "imported": strconv.Itoa(c.Status[domain.ItemImported]),
		"existing": strconv.Itoa(c.Status[domain.ItemExisting] + c.Status[domain.ItemDeleted]),
		"skipped":  strconv.Itoa(c.Status[domain.ItemSkipped]), "requestedBy": i.RequestedBy}
	if i.ErrorCode != "" {
		d["error"] = i.ErrorCode
	}
	return d, nil
}

// enqueue queues the import's current step; the key makes a repeated use case send it once.
func (m *Imports) enqueue(ctx context.Context, i domain.Import) error {
	body, err := json.Marshal(importStep{ImportID: i.ID, Step: i.Step})
	if err != nil {
		return err
	}
	return m.Outbox.Enqueue(ctx, messaging.Message{Adapter: importAdapter, Topic: TopicImport,
		Key: "import/" + i.ID + "/" + strconv.Itoa(i.Step), Payload: body})
}

// ---- steps (outbox)

// HandleStep is the outbox handler of TopicImport. A message of a finished, cancelled or replaced step does nothing.
func (m *Imports) HandleStep(ctx context.Context, d messaging.Delivery) error {
	var p importStep
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return messaging.Permanent(errors.New("malformed import payload"))
	}
	var i domain.Import
	err := m.update(ctx, p, func(ctx context.Context, cur *domain.Import) error {
		i = *cur
		st, err := m.Board.Repo.Settings(ctx, cur.ProjectID)
		if err != nil {
			return err
		}
		if ok, err := m.Rights.CanManageTracker(ctx, cur.ProjectID, cur.RequestedBy); err != nil {
			return err
		} else if !ok {
			return m.fail(ctx, cur, domain.ImportErrForbidden)
		}
		switch src, err := m.source(ctx, st); {
		case errors.Is(err, ErrSourceNotConnected):
			return m.fail(ctx, cur, domain.ImportErrNotConnected)
		case errors.Is(err, domain.ErrNotLocalTracker):
			return m.fail(ctx, cur, domain.ImportErrProvider)
		case errors.Is(err, domain.ErrImportUnlinked), err == nil && src != cur.Source:
			return m.fail(ctx, cur, domain.ImportErrChanged)
		default:
			return err
		}
	})
	if err == nil {
		switch i.State {
		case domain.ImportPreviewing:
			err = m.previewStep(ctx, p, i)
		case domain.ImportImporting:
			err = m.importStep(ctx, p, i)
		default:
			err = m.linkStep(ctx, p)
		}
	}
	switch {
	case errors.Is(err, errImportStale):
		return nil
	case errors.Is(err, ErrSourceRefused), errors.Is(err, ErrSourceNotConnected):
		return messaging.Permanent(err)
	}
	return err
}

// update runs fn on the import in a transaction when the step is still its current one (else errImportStale). A
// message an operator retried after it went dead reopens the failed import. When fn fails the import (m.fail), the
// step ends there.
func (m *Imports) update(ctx context.Context, p importStep, fn func(ctx context.Context, i *domain.Import) error) error {
	stopped := false
	err := m.Board.inTx(ctx, func(ctx context.Context) error {
		i, err := m.Store.Import(ctx, p.ImportID)
		if errors.Is(err, domain.ErrNotFound) {
			return errImportStale
		}
		if err != nil {
			return err
		}
		if i.Step == p.Step && i.State == domain.ImportFailed && i.Resume != "" {
			i.Reopen(m.Board.Now())
		}
		if i.Step != p.Step || !i.Active() {
			return errImportStale
		}
		if err := fn(ctx, &i); err != nil {
			return err
		}
		stopped = !i.Active() && i.State == domain.ImportFailed
		if err := m.Store.SaveImport(ctx, i); err != nil {
			return err
		}
		if i.Step != p.Step && i.Active() {
			return m.enqueue(ctx, i)
		}
		return nil
	})
	if err == nil && stopped {
		return errImportStale
	}
	return err
}

// fail stops the import with a code and records it.
func (m *Imports) fail(ctx context.Context, i *domain.Import, code string) error {
	i.Fail(code, m.Board.Now())
	details, err := m.auditDetails(ctx, *i)
	if err != nil {
		return err
	}
	return m.Board.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindImportFailed,
		ProjectID: i.ProjectID, Subject: "project:" + i.ProjectID, Details: details})
}

// HandleDead is the dead-letter hook of TopicImport: the import stops and can be continued by a person.
func (m *Imports) HandleDead(ctx context.Context, d messaging.Delivery, cause error) error {
	var p importStep
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		return nil
	}
	i, err := m.Store.Import(ctx, p.ImportID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if i.Step != p.Step || !i.Active() {
		return nil
	}
	code := domain.ImportErrUnavailable
	switch {
	case errors.Is(cause, ErrSourceRefused):
		code = domain.ImportErrRefused
	case errors.Is(cause, ErrSourceNotConnected):
		code = domain.ImportErrNotConnected
	}
	if i.State == domain.ImportImporting && code == domain.ImportErrUnavailable {
		// An outage, or an issue YouTrack cannot return: the others go first when the import continues.
		items, err := m.Store.PendingImportItems(ctx, i.ID, 1)
		if err != nil {
			return err
		}
		last, err := m.Store.LastImportPosition(ctx, i.ID)
		if err != nil {
			return err
		}
		for _, it := range items {
			it.ReadFailed(last)
			if err := m.Store.SaveImportItem(ctx, it); err != nil {
				return err
			}
		}
	}
	if err := m.fail(ctx, &i, code); err != nil {
		return err
	}
	return m.Store.SaveImport(ctx, i)
}

// previewStep reads one page of the open issues. Pages overlap, and only one without anything new ends the list: a
// page may be short because the server caps it, and issues closed meanwhile shift the following ones.
func (m *Imports) previewStep(ctx context.Context, p importStep, i domain.Import) error {
	page, err := m.Source.OpenIssues(ctx, i.Source, i.Scanned, importPage)
	if err != nil {
		return err
	}
	return m.update(ctx, p, func(ctx context.Context, i *domain.Import) error {
		ids := make([]string, 0, len(page))
		for _, s := range page {
			ids = append(ids, s.ID)
		}
		known, err := m.Store.IssueSources(ctx, i.ProjectID, i.Source.Instance, ids)
		if err != nil {
			return err
		}
		items := make([]domain.ImportItem, 0, len(page))
		for n, s := range page {
			if i.Scanned+n >= domain.MaxImportIssues {
				i.Truncated = true
				break
			}
			it := domain.ImportItem{ImportID: i.ID, Position: i.Scanned + n, ExternalID: s.ID, ExternalKey: s.Key,
				StateName: domain.ImportLabel(s.State), Attachments: s.Attachments, Status: domain.ItemPending}
			src, imported := known[s.ID]
			switch {
			case imported && src.IssueID != "":
				it.Status = domain.ItemExisting
			case imported:
				it.Status = domain.ItemDeleted
			case s.Restricted:
				it.Status, it.Reason = domain.ItemSkipped, domain.SkipRestricted
			}
			items = append(items, it)
		}
		added, err := m.Store.AddImportItems(ctx, items)
		if err != nil {
			return err
		}
		if i.Scanned += len(page); len(page) > importOverlap {
			i.Scanned -= importOverlap
		}
		next := domain.ImportPreviewing
		if added == 0 || i.Truncated {
			next = domain.ImportReady
		}
		i.Next(next, m.Board.Now())
		return nil
	})
}

// importStep reads and imports the next few issues. An error after some progress starts a new message with a fresh
// retry budget; an error on the first issue is this message's failure.
func (m *Imports) importStep(ctx context.Context, p importStep, i domain.Import) error {
	items, err := m.Store.PendingImportItems(ctx, i.ID, importBatch)
	if err != nil {
		return err
	}
	started, done := m.Board.Now(), 0
	for _, it := range items {
		if done > 0 && m.Board.Now().Sub(started) >= importStepBudget {
			break
		}
		if err := m.importItem(ctx, p, i.Source, it); err != nil {
			if done == 0 || ctx.Err() != nil || errors.Is(err, errImportStale) {
				return err
			}
			break
		}
		done++
	}
	return m.update(ctx, p, func(ctx context.Context, i *domain.Import) error {
		left, err := m.Store.PendingImportItems(ctx, i.ID, 1)
		if err != nil {
			return err
		}
		next := domain.ImportImporting
		if len(left) == 0 {
			next = domain.ImportLinking
		}
		i.Next(next, m.Board.Now())
		return nil
	})
}

func (m *Imports) importItem(ctx context.Context, p importStep, src domain.ImportProject, it domain.ImportItem) error {
	s, err := m.Source.Issue(ctx, src, it.ExternalID, domain.MaxImportComments)
	skip := ""
	switch {
	case errors.Is(err, ErrSourceIssueGone):
		// One issue, or access to the whole project? The latter must stop the import, not skip everything.
		if _, err := m.Source.OpenIssues(ctx, src, 0, 1); err != nil {
			return err
		}
		skip = domain.SkipGone
	case errors.Is(err, ErrSourceIssueUnusable):
		skip = domain.SkipInvalid
	case err != nil:
		return err
	case s.Restricted:
		skip = domain.SkipRestricted
	case s.Resolved:
		skip = domain.SkipResolved
	}
	if skip == "" {
		err = m.update(ctx, p, func(ctx context.Context, i *domain.Import) error { return m.createCard(ctx, i, it, s) })
		var ve *domain.ValidationError
		if !errors.As(err, &ve) {
			return err
		}
		skip = domain.SkipInvalid
	}
	return m.update(ctx, p, func(ctx context.Context, _ *domain.Import) error {
		it.Status, it.Reason = domain.ItemSkipped, skip
		return m.Store.SaveImportItem(ctx, it)
	})
}

// createCard makes the card with its labels and comments, records its source and ticks the item off.
func (m *Imports) createCard(ctx context.Context, i *domain.Import, it domain.ImportItem, s SourceIssue) error {
	b := m.Board
	st, err := b.Repo.Settings(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	if st.Provider != domain.ProviderLocal {
		return m.fail(ctx, i, domain.ImportErrProvider)
	}
	if known, err := m.Store.IssueSources(ctx, i.ProjectID, i.Source.Instance, []string{s.ID}); err != nil {
		return err
	} else if src, ok := known[s.ID]; ok {
		it.Status = domain.ItemExisting
		if src.IssueID == "" {
			it.Status = domain.ItemDeleted
		}
		return m.Store.SaveImportItem(ctx, it)
	}
	if n, err := b.Repo.CountIssues(ctx, i.ProjectID); err != nil {
		return err
	} else if n >= domain.MaxIssuesPerProject {
		return m.fail(ctx, i, domain.ImportErrBoardFull)
	}
	cols, err := b.Repo.Columns(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	state := domain.ImportLabel(s.State)
	columnID := importColumn(cols, i.StateColumns, state)
	rank, err := b.rankAt(ctx, columnID, "", "", "")
	if err != nil {
		return err
	}
	labels, skipped, err := m.labels(ctx, i.ProjectID, s.Tags)
	if err != nil {
		return err
	}
	desc, cut := domain.ImportText(s.Description, domain.MaxDescriptionBytes)
	in := domain.IssueInput{Title: domain.ImportTitle(s.Title, s.Key), Description: desc,
		Priority: domain.ImportPriority(s.Priority), Labels: labels}
	if s.EstimateMinutes != nil && *s.EstimateMinutes > 0 {
		in.EstimateMinutes = s.EstimateMinutes
	}
	now := b.Now()
	card, err := domain.NewIssue(b.NewID(), i.ProjectID, st.TakeNumber(), columnID, rank, in, i.RequestedBy, now)
	if err != nil {
		return err
	}
	if err := b.Repo.CreateIssue(ctx, &card); err != nil {
		return err
	}
	if err := b.Repo.SaveSettings(ctx, &st); err != nil { // the counter; bumps the board version
		return err
	}
	t := &i.Totals
	src := domain.IssueSource{ProjectID: i.ProjectID, Instance: i.Source.Instance, ExternalID: s.ID, ExternalKey: s.Key,
		IssueID: card.ID, ImportedAt: now}
	for _, l := range s.Links[:min(len(s.Links), domain.MaxImportLinks)] {
		src.Links = append(src.Links, domain.ImportLink{Kind: l.Kind(), To: l.To})
	}
	t.LinksSkipped += len(s.Links) - len(src.Links)
	src.Linked = len(src.Links) == 0
	if err := m.Store.AddIssueSource(ctx, src); err != nil {
		return err
	}
	if err := b.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: card.ID, At: now, Actor: "user:" + i.RequestedBy,
		Field: "created", New: card.Key(st.Key).String()}}); err != nil {
		return err
	}
	t.LabelsSkipped += skipped
	t.CommentsSkipped += s.CommentsOmitted
	if cut {
		t.TextsCut++
	}
	for _, c := range s.Comments {
		if c.Restricted {
			t.CommentsSkipped++
			continue
		}
		if strings.TrimSpace(c.Body) == "" {
			continue
		}
		m1, cut := domain.NewImportedComment(b.NewID(), card.ID, c.Author, c.At, c.Body)
		if m1.Validate() != nil {
			t.CommentsSkipped++
			continue
		}
		if cut {
			t.TextsCut++
		}
		if err := b.Repo.SaveComment(ctx, m1); err != nil {
			return err
		}
		t.Comments++
	}
	it.Status, it.StateName, it.Attachments = domain.ItemImported, state, s.Attachments
	return m.Store.SaveImportItem(ctx, it)
}

// labelColors are the colours of labels made from tags, picked by the name.
var labelColors = []string{"#3b82f6", "#10b981", "#f59e0b", "#ef4444", "#8b5cf6", "#06b6d4", "#ec4899", "#64748b"}

// labels finds or creates the project's labels for the tags; those over the card's or the project's limit are
// counted as skipped.
func (m *Imports) labels(ctx context.Context, projectID string, tags []string) (ids []string, skipped int, err error) {
	if len(tags) == 0 {
		return nil, 0, nil
	}
	ls, err := m.Board.Repo.Labels(ctx, projectID)
	if err != nil {
		return nil, 0, err
	}
	for _, tag := range tags {
		name := domain.ImportLabel(tag)
		if name == "" {
			continue
		}
		at := slices.IndexFunc(ls, func(l domain.Label) bool { return strings.EqualFold(l.Name, name) })
		if at >= 0 && slices.Contains(ids, ls[at].ID) {
			continue
		}
		if len(ids) == domain.MaxLabels || (at < 0 && len(ls) >= MaxLabelsPerProject) {
			skipped++
			continue
		}
		if at < 0 {
			h := fnv.New32a()
			_, _ = h.Write([]byte(strings.ToLower(name)))
			l := domain.Label{ID: m.Board.NewID(), ProjectID: projectID, Name: name,
				Color: labelColors[int(h.Sum32()%1024)%len(labelColors)]}
			if err := m.Board.Repo.SaveLabel(ctx, l); err != nil {
				return nil, 0, fmt.Errorf("label %q: %w", name, err)
			}
			ls = append(ls, l)
			at = len(ls) - 1
		}
		ids = append(ids, ls[at].ID)
	}
	return ids, skipped, nil
}

// linkStep adds the links of the next imported issues to cards on the board; it reads nothing from YouTrack. Only
// links of newly created cards are added, so a link removed on the board does not come back.
func (m *Imports) linkStep(ctx context.Context, p importStep) error {
	return m.update(ctx, p, func(ctx context.Context, i *domain.Import) error {
		now := m.Board.Now()
		items, err := m.Store.UnlinkedSources(ctx, i.ProjectID, i.Source.Instance, importLinkBatch)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			i.Next(domain.ImportCompleted, now)
			details, err := m.auditDetails(ctx, *i)
			if err != nil {
				return err
			}
			return m.Board.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindImportFinished,
				ProjectID: i.ProjectID, Subject: "project:" + i.ProjectID, Details: details})
		}
		if err := m.link(ctx, i, items); err != nil {
			return err
		}
		i.Next(domain.ImportLinking, now)
		return nil
	})
}

func (m *Imports) link(ctx context.Context, i *domain.Import, items []domain.IssueSource) error {
	repo := m.Board.Repo
	var ids []string
	for _, it := range items {
		for _, l := range it.Links {
			ids = append(ids, l.To)
		}
	}
	sources, err := m.Store.IssueSources(ctx, i.ProjectID, i.Source.Instance, uniq(ids))
	if err != nil {
		return err
	}
	var b boardLinks
	if b.blocks, err = repo.BlocksGraph(ctx, i.ProjectID); err != nil {
		return err
	}
	if b.parents, err = repo.Parents(ctx, i.ProjectID); err != nil {
		return err
	}
	for _, it := range items {
		from := it.IssueID
		for _, l := range it.Links {
			to := sources[l.To].IssueID
			if to == "" || from == to {
				i.Totals.LinksSkipped++
				continue
			}
			added, err := m.addLink(ctx, i, b, from, to, l.Kind)
			if err != nil {
				return err
			}
			if added {
				i.Totals.Links++
			}
		}
		if err := m.Store.SourceLinked(ctx, it); err != nil {
			return err
		}
	}
	return repo.BumpBoard(ctx, i.ProjectID)
}

// boardLinks are the project's links that new ones are checked against.
type boardLinks struct {
	blocks  map[string][]string // card -> the cards it blocks
	parents map[string]string   // subtask -> its parent
}

// addLink links two cards as the link reads from the first one; a dependency that would close a cycle, and a parent the board
// does not allow (a second one, a cycle), are added as "relates". false: already linked.
func (m *Imports) addLink(ctx context.Context, i *domain.Import, b boardLinks, self, other, kind string) (bool, error) {
	l, err := domain.NewLinkFrom(self, other, kind)
	if err != nil {
		return false, err
	}
	switch l.Kind {
	case domain.LinkBlocks:
		err = domain.CheckBlocksCycle(l.From, l.To, func(id string) []string { return b.blocks[id] })
	case domain.LinkParent:
		err = domain.CheckParent(l.From, l.To, b.parents)
	}
	if err != nil {
		if l, err = domain.NewLink(l.From, l.To, domain.LinkRelates); err != nil {
			return false, err
		}
	}
	l.CreatedBy, l.CreatedAt = "user:"+i.RequestedBy, m.Board.Now()
	if err := m.Board.Repo.AddLink(ctx, l); errors.Is(err, domain.ErrLinkExists) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	switch l.Kind {
	case domain.LinkBlocks:
		b.blocks[l.From] = append(b.blocks[l.From], l.To)
	case domain.LinkParent:
		b.parents[l.To] = l.From
	}
	return true, nil
}
