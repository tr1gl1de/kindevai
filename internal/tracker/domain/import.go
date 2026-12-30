package domain

import (
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Import of the open issues of the project's linked YouTrack project into its local board (KIN-252, RFC KB
// KIN-A-34 §9, §12-3): a separate, explicit action of the Owner or a project admin. A preview lists the open issues;
// after the confirmation each one becomes a card once, then the links between imported cards are added. Everything
// read from YouTrack is untrusted text: it becomes card text and labels, never an assignee, a permission or a run.

var (
	// ErrImportNotReady: there is no finished preview to import.
	ErrImportNotReady = errors.New("import preview is not ready")
	// ErrImportRunning: a preview or an import of the project is running.
	ErrImportRunning = errors.New("an import is running")
	// ErrImportNotRunning: there is nothing to cancel.
	ErrImportNotRunning = errors.New("no import is running")
	// ErrImportUnlinked: the project is not linked to a YouTrack project.
	ErrImportUnlinked = errors.New("project is not linked to a YouTrack project")
	// ErrNotLocalTracker: the project's tracker is not the built-in board.
	ErrNotLocalTracker = errors.New("project does not use the local tracker")
)

// Import bounds.
const (
	MaxImportIssues   = MaxIssuesPerProject
	MaxImportComments = 200 // per issue, the newest
	MaxImportLinks    = 100 // per issue
	maxImportAuthor   = 80  // runes
)

// ImportAuthorID marks the comments an import created: their author is named in the text only.
const ImportAuthorID = "youtrack"

// ImportCutNote ends a text that was longer than the board allows.
const ImportCutNote = "\n\n… (cut on import)"

// ImportState is the phase of an import.
type ImportState string

const (
	ImportPreviewing ImportState = "previewing" // listing the open issues
	ImportReady      ImportState = "ready"      // the preview waits for a decision
	ImportImporting  ImportState = "importing"  // creating cards
	ImportLinking    ImportState = "linking"    // adding the links between them
	ImportCompleted  ImportState = "completed"
	ImportFailed     ImportState = "failed" // Resume tells the phase to continue
	ImportCancelled  ImportState = "cancelled"
)

// Why an import stopped (Import.ErrorCode).
const (
	ImportErrUnavailable  = "source_unavailable" // YouTrack did not answer within the delivery's retries
	ImportErrRefused      = "source_refused"     // YouTrack refused the token or the query
	ImportErrNotConnected = "source_not_connected"
	ImportErrChanged      = "source_changed" // the project was linked to another YouTrack project, or unlinked
	ImportErrProvider     = "not_local_tracker"
	ImportErrBoardFull    = "board_full"
	ImportErrForbidden    = "forbidden" // the person who started it no longer manages the project
	ImportErrInternal     = "internal"
)

// ImportProject is the YouTrack project an import reads.
type ImportProject struct {
	Key      string // short name, e.g. "KIN"
	Instance string // base URL of the YouTrack instance
}

// URL is the project's issue list in YouTrack.
func (p ImportProject) URL() string {
	return strings.TrimRight(p.Instance, "/") + "/issues/" + url.PathEscape(p.Key)
}

// Import is one preview with the import it may lead to; a project keeps its latest one. Step numbers its queue
// messages: a message of another step is stale.
type Import struct {
	ID           string
	ProjectID    string
	Source       ImportProject
	RequestedBy  string
	State        ImportState
	Resume       ImportState // the phase a failed import continues with; "" = only a new preview
	Step         int
	Scanned      int  // where the next preview page starts
	Truncated    bool // more open issues than MaxImportIssues
	StateColumns map[string]string
	Totals       ImportTotals
	ErrorCode    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	FinishedAt   *time.Time
}

// ImportTotals counts what the import did besides cards and what it left out.
type ImportTotals struct {
	Comments        int `json:"comments"`
	CommentsSkipped int `json:"commentsSkipped"` // restricted in YouTrack, or older than the newest MaxImportComments
	LabelsSkipped   int `json:"labelsSkipped"`   // over the card's or the project's label limit
	TextsCut        int `json:"textsCut"`        // descriptions and comments longer than the board allows
	Links           int `json:"links"`
	LinksSkipped    int `json:"linksSkipped"` // to issues that are not on the board
}

// NewImport starts a preview.
func NewImport(id, projectID string, src ImportProject, by string, now time.Time) Import {
	return Import{ID: id, ProjectID: projectID, Source: src, RequestedBy: by, State: ImportPreviewing, Step: 1,
		StateColumns: map[string]string{}, CreatedAt: now, UpdatedAt: now}
}

// Active reports that the import has a queue message on its way.
func (i Import) Active() bool {
	return i.State == ImportPreviewing || i.State == ImportImporting || i.State == ImportLinking
}

// Next finishes the current step and moves to the state (the same one to continue it).
func (i *Import) Next(s ImportState, now time.Time) {
	i.State, i.UpdatedAt = s, now
	i.Step++
	if s == ImportCompleted {
		i.FinishedAt = &now
	}
}

// Start imports what the preview found, or continues a failed import where it stopped. stateColumns (state name ->
// column) replaces the mapping unless nil.
func (i *Import) Start(stateColumns map[string]string, now time.Time) error {
	phase := ImportImporting
	switch {
	case i.Active():
		if i.State == ImportPreviewing {
			return ErrImportNotReady
		}
		return ErrImportRunning
	case i.State == ImportFailed && i.Resume != "":
		phase = i.Resume
	case i.State != ImportReady:
		return ErrImportNotReady
	}
	if stateColumns != nil {
		i.StateColumns = stateColumns
	}
	i.Reopen(now)
	i.Next(phase, now)
	return nil
}

// Reopen puts a failed import back into the phase it stopped in, at the same step.
func (i *Import) Reopen(now time.Time) {
	if i.Resume != "" {
		i.State = i.Resume
	}
	i.ErrorCode, i.Resume, i.FinishedAt, i.UpdatedAt = "", "", nil, now
}

// Fail stops the import with a code; what it already created stays.
func (i *Import) Fail(code string, now time.Time) {
	i.Resume = ""
	if i.State == ImportImporting || i.State == ImportLinking {
		i.Resume = i.State
	}
	i.State, i.ErrorCode, i.FinishedAt, i.UpdatedAt = ImportFailed, code, &now, now
}

// Cancel stops the import for good; what it already created stays.
func (i *Import) Cancel(now time.Time) error {
	if !i.Active() {
		return ErrImportNotRunning
	}
	i.State, i.Resume, i.FinishedAt, i.UpdatedAt = ImportCancelled, "", &now, now
	i.Step++
	return nil
}

// ImportItemStatus is what becomes of one issue of an import.
type ImportItemStatus string

const (
	ItemPending  ImportItemStatus = "pending"
	ItemImported ImportItemStatus = "imported"
	ItemExisting ImportItemStatus = "existing" // its card is on the board: not touched
	ItemDeleted  ImportItemStatus = "deleted"  // its card was deleted from the board: not created again
	ItemSkipped  ImportItemStatus = "skipped"  // see Reason
)

// Why an issue is skipped (ImportItem.Reason).
const (
	SkipRestricted = "restricted" // visible to some people only; the board is open to all project members
	SkipResolved   = "resolved"   // closed since the preview
	SkipGone       = "gone"       // deleted, moved to another project or not readable
	SkipInvalid    = "invalid"    // too large, or YouTrack keeps failing to return it
)

// maxItemFailures is how many retry budgets an issue may use up before it is left out.
const maxItemFailures = 2

// ReadFailed records that reading the issue used up a message's retries: it moves behind last (the import's other
// issues go first), and is left out the second time, so one unreadable issue does not stop the import for good.
func (i *ImportItem) ReadFailed(last int) {
	i.Failures++
	i.Position = last + 1
	if i.Failures >= maxItemFailures {
		i.Status, i.Reason = ItemSkipped, SkipInvalid
	}
}

// ImportItem is one issue of an import, in source order.
type ImportItem struct {
	ImportID    string
	Position    int
	ExternalID  string // YouTrack's internal id: it survives a change of the readable id
	ExternalKey string // readable id, e.g. "KIN-12"
	StateName   string // "" = the issue has no state field
	Attachments int
	Status      ImportItemStatus
	Reason      string
	Failures    int // how often reading it used up a message's retries
}

// ImportLink is a link of an imported issue, seen from it.
type ImportLink struct {
	Kind string `json:"kind"` // blocks | blocked_by | parent | subtask | relates
	To   string `json:"to"`   // external id
}

// IssueSource is the issue a card was imported from.
type IssueSource struct {
	ProjectID   string
	Instance    string
	ExternalID  string
	ExternalKey string
	IssueID     string // "" = the card was deleted
	ImportedAt  time.Time
	Links       []ImportLink // until they are added to the card
	Linked      bool
}

// URL is the issue's page in YouTrack.
func (s IssueSource) URL() string {
	return strings.TrimRight(s.Instance, "/") + "/issue/" + s.ExternalKey
}

// SourceLink is a YouTrack issue link as seen from an issue: Outward when the issue is the link's source.
type SourceLink struct {
	Outward        bool
	Type           string
	SourceToTarget string // e.g. "is required for"
	TargetToSource string // e.g. "depends on"
}

// Kind maps the link onto the board's kinds. YouTrack's own types Subtask and Depend are known by their name, which is
// the same in every language; another type blocks when it is worded so, and relates otherwise.
func (l SourceLink) Kind() string {
	switch name := strings.TrimSpace(l.Type); {
	case strings.EqualFold(name, "Subtask") && l.Outward:
		return string(LinkParent)
	case strings.EqualFold(name, "Subtask"):
		return kindSubtask
	case strings.EqualFold(name, "Depend") && l.Outward:
		return string(LinkBlocks)
	case strings.EqualFold(name, "Depend"):
		return kindBlockedBy
	}
	word := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	blocks := func(s string) bool { return s == "blocks" || s == "is required for" }
	blocked := func(s string) bool { return s == "depends on" || s == "is blocked by" || s == "blocked by" }
	st, ts := word(l.SourceToTarget), word(l.TargetToSource)
	var sourceBlocks bool
	switch {
	case blocks(st) || blocked(ts):
		sourceBlocks = true
	case blocked(st) || blocks(ts):
		sourceBlocks = false
	default:
		return string(LinkRelates)
	}
	if sourceBlocks == l.Outward {
		return string(LinkBlocks)
	}
	return kindBlockedBy
}

// ImportTitle makes a card title of an issue summary: one line of printable characters, cut to the limit; fallback
// when nothing is left.
func ImportTitle(s, fallback string) string {
	if s = oneLine(s, MaxTitleLen); s == "" {
		return fallback
	}
	return s
}

// ImportLabel makes a label name of a tag; "" when nothing is left.
func ImportLabel(s string) string { return oneLine(s, MaxLabelNameLen) }

func oneLine(s string, maxLen int) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, ""), func(r rune) bool {
		return unicode.IsSpace(r)
	}), " ")
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxLen {
		return string(r[:maxLen-1]) + "…"
	}
	return s
}

// ImportText makes a Markdown text of a description or comment: valid UTF-8 without control characters, cut (with
// ImportCutNote) to maxBytes.
func ImportText(s string, maxBytes int) (text string, cut bool) {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	if len(s) <= maxBytes {
		return s, false
	}
	s = s[:max(maxBytes-len(ImportCutNote), 0)]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + ImportCutNote, true
}

var mdEscape = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`,
	">", `\>`, "#", `\#`, "|", `\|`, "~", `\~`)

// NewImportedComment keeps a comment's author and date as text: no platform account is guessed from a YouTrack name.
func NewImportedComment(id, issueID, author string, at time.Time, body string) (c Comment, cut bool) {
	if author = oneLine(author, maxImportAuthor); author == "" {
		author = "?"
	}
	head := "> YouTrack · " + mdEscape.Replace(author) + " · " + at.UTC().Format("2006-01-02 15:04") + " UTC\n\n"
	text, cut := ImportText(body, MaxCommentBytes-len(head))
	return Comment{ID: id, IssueID: issueID, AuthorKind: AuthorSystem, AuthorID: ImportAuthorID, Body: head + text,
		CreatedAt: at.UTC()}, cut
}

// Imported reports a comment an import created: a person wrote it in YouTrack.
func (c Comment) Imported() bool { return c.AuthorKind == AuthorSystem && c.AuthorID == ImportAuthorID }

func containsAny(s string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// ImportPriority maps a YouTrack priority name (default bundle, EN/RU) onto a card priority; an unknown one is
// normal.
func ImportPriority(name string) Priority {
	switch s := strings.ToLower(name); {
	case containsAny(s, "show-stopper", "showstopper", "blocker", "critical", "критич", "неотлож"):
		return PriorityCritical
	case containsAny(s, "major", "high", "urgent", "высок", "серьезн", "серьёзн", "срочн"):
		return PriorityHigh
	case containsAny(s, "minor", "low", "trivial", "низк", "незначит"):
		return PriorityLow
	}
	return PriorityNormal
}

// SuggestCategory proposes the column category of a YouTrack state by its name (EN/RU); the person importing may
// choose another column. An unknown state goes to the backlog.
func SuggestCategory(state string) Category {
	switch s := strings.ToLower(state); {
	case containsAny(s, "block", "wait", "hold", "блок", "ожид", "пауз"):
		return CategoryBlocked
	case containsAny(s, "review", "verif", "test", "qa", "ревью", "провер", "тест"):
		return CategoryReview
	case containsAny(s, "progress", "develop", "doing", "в работе", "разработ", "выполняется"):
		return CategoryInProgress
	case containsAny(s, "done", "fixed", "closed", "complete", "готово", "закры", "исправлен", "заверш"):
		return CategoryDone
	case containsAny(s, "to do", "todo", "open", "submitted", "ready", "new", "selected", "к выполнению", "открыт",
		"новая", "новый"):
		return CategoryTodo
	}
	return CategoryBacklog
}
