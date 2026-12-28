// Package artifacts adds the files agents returned to the catalogue (KIN-706): an external agent lists a project's or a
// task's files and reads the text ones in parts. Every other kind goes over HTTP (GET /mcp/artifacts/{id}) with the same
// rights. Text leaves masked either way; text that cannot be masked does not leave (the panel has it). The runs of the panel's own agents are not offered these operations (their lists are closed).
package artifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The operations' names.
const (
	List = "list_artifacts"
	Read = "read_artifact"
)

const (
	defaultPage = 20
	maxPage     = 50
	// MaxText is the longest text that is masked, and so sent: what the panel previews, and the longest document of a report.
	MaxText = 1 << 20
	// partRunes is one part. The transport cuts strings at 8000 characters, and a cut would lose text.
	partRunes = 7000
)

// Artifacts are the agents' files as operations.
type Artifacts struct {
	workflow *workflowapp.Service

	// The file read last, masked: it is read part after part, and masking 1 MiB for each would cost more than the rest.
	// The lock also keeps that to one file at a time.
	mu           sync.Mutex
	lastID, last string
}

// New returns the operations.
func New(workflow *workflowapp.Service) *Artifacts { return &Artifacts{workflow: workflow} }

// Extensions are the operations for the catalogue.
func (a *Artifacts) Extensions() []app.Extension {
	return []app.Extension{
		{Operation: app.Operation{Name: List, Right: app.RightView,
			Description: "List the files agents returned, newest first: the project's own files, such as reports of its chat " +
				"(Owner or project admin), or with taskId the files of that task. Read a text file with " + Read + "; get a " +
				"file of any other kind by GET <this server's address>/artifacts/<id> with the same Authorization header.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"projectId":{"type":"string","description":"Project id, from list_projects."},` +
				`"taskId":{"type":"string","description":"Only the files of this task of the project, from list_tasks."},` +
				`"limit":{"type":"integer","description":"Page size, 1-50 (default 20)."},` +
				`"cursor":{"type":"string","description":"nextCursor of the previous page."}},` +
				`"required":["projectId"],"additionalProperties":false}`)},
			Do: a.list},
		{Operation: app.Operation{Name: Read, Right: app.RightView,
			Description: "Read a text file (kind text, markdown, csv or json, at most 1 MiB) from " + List + " in parts of about " +
				"7000 characters. Call again with offset = next until there is no next; the parts joined are the whole file, with " +
				"secrets masked. Get a file of another kind by GET <this server's address>/artifacts/<id> with the same " +
				"Authorization header; longer text is only in the panel.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"id":{"type":"string","description":"File id, from ` + List + `."},` +
				`"offset":{"type":"integer","description":"next of the previous part; default 0, the start."}},` +
				`"required":["id"],"additionalProperties":false}`)},
			ProjectOf: a.projectOf, Do: a.read},
	}
}

// File is one file.
type File struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"taskId,omitempty"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`             // text | markdown | csv | json | image | pdf | office | archive | binary
	Size      int64     `json:"size"`             // bytes
	SHA256    string    `json:"sha256,omitempty"` // not of text: it goes out masked, and the hash would let a short secret be guessed
	Readable  bool      `json:"readable"`         // read_artifact takes it
	CreatedAt time.Time `json:"createdAt"`
}

// Page is the answer of list_artifacts.
type Page struct {
	Artifacts  []File `json:"artifacts"`
	NextCursor string `json:"nextCursor,omitempty"`
}

func readable(a domain.Artifact) bool { return a.Kind.Textual() && a.Size <= MaxText }

func (a *Artifacts) list(ctx context.Context, s app.Subject, raw json.RawMessage, call *app.Call) (any, error) {
	var in struct {
		ProjectID, TaskID, Cursor string
		Limit                     int
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, app.Refuse("an argument has the wrong type")
	}
	if s.OnlyTask != "" && s.OnlyTask != in.TaskID {
		return nil, app.ErrNotFound
	}
	var all []domain.Artifact
	var err error
	if in.TaskID == "" {
		all, err = a.workflow.ProjectFiles(ctx, s.Principal, in.ProjectID)
	} else if all, err = a.workflow.ProjectTaskArtifacts(ctx, s.Principal, in.ProjectID, in.TaskID); err == nil {
		call.TaskID = in.TaskID
	}
	if err != nil {
		return nil, refusal(err)
	}
	if in.Cursor != "" { // the id of the last file of the page before
		i := slices.IndexFunc(all, func(f domain.Artifact) bool { return f.ID == in.Cursor })
		if i < 0 {
			return nil, app.Refuse("the cursor is not valid any more: list from the start")
		}
		all = all[i+1:]
	}
	limit := defaultPage
	if in.Limit > 0 {
		limit = min(in.Limit, maxPage)
	}
	out := Page{Artifacts: []File{}}
	if len(all) > limit {
		all = all[:limit]
		out.NextCursor = all[limit-1].ID
	}
	for _, f := range all {
		v := File{ID: f.ID, TaskID: f.TaskID, Name: f.Name, Kind: string(f.Kind), Size: f.Size, Readable: readable(f), CreatedAt: f.CreatedAt}
		if !f.Kind.Textual() {
			v.SHA256 = f.SHA256
		}
		out.Artifacts = append(out.Artifacts, v)
	}
	return out, nil
}

func (a *Artifacts) projectOf(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct{ ID string }
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", app.Refuse("an argument has the wrong type")
	}
	id, err := a.workflow.ArtifactProject(ctx, in.ID)
	return id, refusal(err)
}

// Part is the answer of read_artifact.
type Part struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
	Text   string `json:"text"`
	// Next is the offset of the next part; none: this is the last one.
	Next int `json:"next,omitempty"`
}

func (a *Artifacts) read(ctx context.Context, s app.Subject, raw json.RawMessage, call *app.Call) (any, error) {
	var in struct {
		ID     string
		Offset int
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, app.Refuse("an argument has the wrong type")
	}
	d, err := a.open(ctx, s, in.ID, viaTool, call)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.File.Close() }()
	f := d.Artifact
	if !f.Kind.Textual() {
		return nil, app.Refuse("not a text file: get it by GET <this server's address>/artifacts/" + f.ID + " with the same Authorization header")
	}
	text, err := a.masked(d)
	if err != nil {
		return nil, err
	}
	if in.Offset < 0 || in.Offset > len(text) || in.Offset < len(text) && !utf8.RuneStart(text[in.Offset]) {
		return nil, app.Refuse("offset must be 0 or the next of an earlier part")
	}
	part := cut(text[in.Offset:])
	out := Part{ID: f.ID, Name: f.Name, Kind: string(f.Kind), Offset: in.Offset, Text: part}
	if end := in.Offset + len(part); end < len(text) {
		out.Next = end
	}
	// A later part belongs to the download its first one was recorded for.
	if err := a.workflow.RecordArtifactDownload(ctx, d, in.Offset > 0); err != nil {
		return nil, err
	}
	return out, nil
}

// The ways a file goes out, as the audit log tells them.
const (
	viaTool = Read
	viaHTTP = "http"
)

// Download opens a file to send over HTTP: text masked, any other kind as stored. The caller closes it and records the
// download when it sends the file. The scope of the subject is the catalogue's to check.
func (a *Artifacts) Download(ctx context.Context, s app.Subject, id string, call *app.Call) (workflowapp.ArtifactDownload, error) {
	d, err := a.open(ctx, s, id, viaHTTP, call)
	if err != nil {
		return d, err
	}
	d.SentName, d.SentTag = redact.Outbound(d.Artifact.Name), d.Artifact.SHA256
	if !d.Artifact.Kind.Textual() {
		return d, nil
	}
	text, err := a.masked(d)
	_ = d.File.Close()
	if err != nil {
		return workflowapp.ArtifactDownload{}, err
	}
	sum := sha256.Sum256([]byte(text))
	d.File, d.SentTag = memoryFile{strings.NewReader(text)}, hex.EncodeToString(sum[:])
	return d, nil
}

// memoryFile is a masked text as an opened file.
type memoryFile struct{ *strings.Reader }

func (memoryFile) Close() error { return nil }

// open opens a file with the rights the person has now, and names its task in the call.
func (a *Artifacts) open(ctx context.Context, s app.Subject, id, via string, call *app.Call) (workflowapp.ArtifactDownload, error) {
	d, err := a.workflow.OpenArtifactByID(ctx, s.Principal, id,
		workflowapp.ArtifactClient{ID: s.Origin.Ref, Name: s.Origin.Name, Via: via})
	if err != nil {
		return d, refusal(err)
	}
	if s.OnlyTask != "" && s.OnlyTask != d.Artifact.TaskID {
		_ = d.File.Close()
		return workflowapp.ArtifactDownload{}, app.ErrNotFound
	}
	call.TaskID = d.Artifact.TaskID
	return d, nil
}

// masked is the file's text with its secrets masked. The whole file is masked before it is cut into parts: a secret on
// the border of two would not be recognised, and the offsets are the same at every call.
// Text that is too long or not UTF-8 is refused: nobody could say what it holds.
func (a *Artifacts) masked(d workflowapp.ArtifactDownload) (string, error) {
	if !readable(d.Artifact) {
		return "", app.Refuse(fmt.Sprintf("text longer than %d bytes is not sent here, as its secrets are not masked: download it in the panel", MaxText))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastID == d.Artifact.ID {
		return a.last, nil
	}
	b, err := io.ReadAll(io.LimitReader(d.File, MaxText+1))
	if err != nil {
		return "", fmt.Errorf("reading artifact %s: %w", d.Artifact.ID, err)
	}
	if len(b) > MaxText || !utf8.Valid(b) { // only the start was checked when it was stored
		return "", app.Refuse("the file is not valid UTF-8 text, so its secrets are not masked: download it in the panel")
	}
	a.lastID, a.last = d.Artifact.ID, redact.Outbound(string(b))
	return a.last, nil
}

// cut is the first part of the text: whole lines when they fit, else whole words, else as many characters as fit.
func cut(text string) string {
	end, n := len(text), 0
	for i := range text {
		if n == partRunes {
			end = i
			break
		}
		n++
	}
	if end == len(text) {
		return text
	}
	for _, sep := range []string{"\n", " "} {
		if i := strings.LastIndex(text[:end], sep); i >= 0 {
			return text[:i+1]
		}
	}
	return text[:end]
}

// refusal words what the client may be told; anything else stays internal.
func refusal(err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound): // also a member who may not manage the project's AI: as in the panel
		return app.ErrNotFound
	case errors.Is(err, workflowapp.ErrArtifactsUnavailable):
		return app.Refuse("files are not available")
	}
	return err
}
