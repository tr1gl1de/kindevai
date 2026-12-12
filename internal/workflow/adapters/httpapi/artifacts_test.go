package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// kindLog records the audit kinds.
type kindLog struct {
	mu    sync.Mutex
	kinds []string
}

func (l *kindLog) Record(_ context.Context, e auditapp.Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.kinds = append(l.kinds, e.Kind)
	return nil
}

func (l *kindLog) count(kind string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, k := range l.kinds {
		if k == kind {
			n++
		}
	}
	return n
}

type artifactEnv struct {
	t      *testing.T
	do     func(user, method, path, body string, out any) int
	get    func(user, path string) (*http.Response, []byte)
	svc    *app.Service
	task   string
	root   string
	url    string
	client *http.Client // the test server's own; never http.DefaultClient (KIN-286)
	run    domain.PlanningRun
	fence  int64
}

// artifactServer is the task API with artifacts on and a plan chat turn running on runner r1.
func artifactServer(t *testing.T, lim domain.ArtifactLimits) *artifactEnv {
	t.Helper()
	srv, id, svc, _ := discussionSetup(t)
	repo := svc.Repo.(*sqlite.Repository)
	root := filepath.Join(t.TempDir(), "outputs")
	svc.Artifacts, svc.ArtifactFiles, svc.ArtifactUploads, svc.ArtifactLimits = repo, attachfs.Store{Root: root},
		app.NewArtifactGate(), lim
	svc.ArtifactDownloads = app.NewArtifactDownloads()
	e := &artifactEnv{t: t, svc: svc, task: id, root: root, url: srv.URL, client: srv.Client(),
		do: func(user, method, path, body string, out any) int { return call(t, srv, user, method, path, body, out) }}
	e.get = func(user, path string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+path, nil)
		req.Header.Set("X-User", user)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, b
	}
	if c := e.do("owner", "POST", "/api/tasks/"+id+"/discussion/messages", `{"text":"make a research report"}`, nil); c != http.StatusAccepted {
		t.Fatalf("post %d", c)
	}
	run, err := repo.LatestPlanningRun(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if e.fence, _, err = run.Assign("r1", domain.AgentChoice{Agent: "claude"}, svc.Now(), time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.SavePlanningRun(t.Context(), &run); err != nil {
		t.Fatal(err)
	}
	e.run = run
	return e
}

func (e *artifactEnv) attempt() app.ArtifactAttempt {
	return app.ArtifactAttempt{Runner: "r1", Step: e.run.StepID(), Fence: e.fence}
}

func (e *artifactEnv) store(at app.ArtifactAttempt, name string, data []byte) (domain.Artifact, error) {
	sum := sha256.Sum256(data)
	return e.svc.StoreArtifact(e.t.Context(), at, app.ArtifactManifest{Name: name, Size: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:])}, bytes.NewReader(data))
}

func artifactErr(err error) string {
	var ae *domain.ArtifactError
	if errors.As(err, &ae) {
		return ae.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

// AC (KIN-131): a current attempt's files are stored (0600 under outputs/<task>/<id>), typed by their bytes, named
// uniquely per attempt; the answer in the plan chat thread, the task page and the artifact list carry them; any
// member (Viewer included) downloads with safe headers; another project gets 404; the Owner alone deletes.
func TestArtifactsStoreListDownloadDelete(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	md, err := e.store(e.attempt(), "../report.md", []byte("# Report\n<script>x</script>"))
	if err != nil || md.Kind != domain.ArtifactMarkdown || md.Name != "report.md" || md.MessageID == "" {
		t.Fatalf("store md %+v %v", md, err)
	}
	dup, err := e.store(e.attempt(), "report.md", []byte("# Again"))
	if err != nil || dup.Name != "report (2).md" {
		t.Fatalf("store duplicate %+v %v", dup, err)
	}
	bin, err := e.store(e.attempt(), "tool.pdf", []byte("MZ\x90\x00binary"))
	if err != nil || bin.Kind != domain.ArtifactBinary {
		t.Fatalf("store exe %+v %v", bin, err)
	}
	fi, err := os.Stat(filepath.Join(e.root, e.task, md.ID))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stored file %v %v", fi, err)
	}
	// The turn ends: its answer carries the artifacts in the thread.
	if err := e.svc.RecordPlanningReport(t.Context(), e.run.StepID(), "r1", e.fence, domain.AgentReport{}, "Here is the report."); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompletePlanningAttempt(t.Context(), e.run.StepID(), "r1", e.fence); err != nil {
		t.Fatal(err)
	}
	var th ThreadView
	if c := e.do("viewer", "GET", "/api/tasks/"+e.task+"/discussion", "", &th); c != http.StatusOK {
		t.Fatalf("thread %d", c)
	}
	var answer *MessageView
	for i := range th.Messages {
		if th.Messages[i].Role == "assistant" {
			answer = &th.Messages[i]
		}
	}
	if answer == nil || len(answer.Artifacts) != 3 || answer.Artifacts[0].ID != md.ID {
		t.Fatalf("answer artifacts %+v", answer)
	}
	var d DetailView
	if c := e.do("viewer", "GET", "/api/tasks/"+e.task, "", &d); c != http.StatusOK || len(d.Artifacts) != 3 {
		t.Fatalf("task page %d %+v", c, d.Artifacts)
	}
	base := "/api/tasks/" + e.task + "/artifacts"
	var list ArtifactListView
	if c := e.do("viewer", "GET", base, "", &list); c != http.StatusOK || len(list.Groups) != 1 || list.CanDelete ||
		len(list.Groups[0].Artifacts) != 3 || list.Groups[0].Artifacts[0].ID != md.ID || list.Groups[0].MessageID == "" {
		t.Fatalf("list %d %+v", c, list)
	}
	// Cross-project and unknown: 404.
	for _, path := range []string{base, base + "/" + md.ID, "/api/tasks/nope/artifacts", base + "/nope"} {
		if c := e.do("outsider", "GET", path, "", nil); c != http.StatusNotFound {
			t.Fatalf("outsider %s %d", path, c)
		}
	}
	if c := e.do("outsider", "DELETE", base+"/"+md.ID, "", nil); c != http.StatusNotFound {
		t.Fatalf("outsider delete %d", c)
	}
	resp, body := e.get("viewer", base+"/"+md.ID)
	h := resp.Header
	if resp.StatusCode != http.StatusOK || string(body) != "# Report\n<script>x</script>" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download %d %v", resp.StatusCode, h)
	}
	resp, _ = e.get("viewer", base+"/"+md.ID+"?inline=1")
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "inline;") ||
		resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("inline md %v", resp.Header)
	}
	resp, _ = e.get("viewer", base+"/"+bin.ID+"?inline=1")
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") ||
		resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("binary must never be inline %v", resp.Header)
	}
	for _, u := range []string{"admin", "member", "viewer"} {
		if c := e.do(u, "DELETE", base+"/"+md.ID, "", nil); c != http.StatusForbidden {
			t.Fatalf("%s delete %d", u, c)
		}
	}
	if c := e.do("owner", "DELETE", base+"/"+md.ID, "", nil); c != http.StatusNoContent {
		t.Fatalf("owner delete %d", c)
	}
	if _, err := os.Stat(filepath.Join(e.root, e.task, md.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file left behind: %v", err)
	}
	if c := e.do("viewer", "GET", base+"/"+md.ID, "", nil); c != http.StatusNotFound {
		t.Fatalf("deleted download %d", c)
	}
	// The attempt ended: its token's attempt is stale, nothing is stored.
	if _, err := e.store(e.attempt(), "late.md", []byte("late")); !errors.Is(err, domain.ErrStaleFence) {
		t.Fatalf("after the attempt: %v", err)
	}
}

// AC: a stale fence, another runner or an unknown step stores nothing; the manifest must match the bytes; per-file,
// per-attempt and quota limits refuse with their codes.
func TestArtifactsRefused(t *testing.T) {
	t.Parallel()
	lim := domain.ArtifactLimits{MaxFileBytes: 10, MaxAttemptBytes: 15, MaxFiles: 2, Quota: 100}
	e := artifactServer(t, lim)
	at := e.attempt()
	for name, bad := range map[string]app.ArtifactAttempt{
		"old fence":    {Runner: "r1", Step: at.Step, Fence: at.Fence - 1},
		"other runner": {Runner: "r2", Step: at.Step, Fence: at.Fence},
		"unknown step": {Runner: "r1", Step: "S-nope", Fence: 1},
	} {
		if _, err := e.store(bad, "a.txt", []byte("x")); !errors.Is(err, domain.ErrStaleFence) {
			t.Errorf("%s: %v", name, err)
		}
	}
	sum := sha256.Sum256([]byte("other"))
	if _, err := e.svc.StoreArtifact(t.Context(), at, app.ArtifactManifest{Name: "a.txt", Size: 5,
		SHA256: hex.EncodeToString(sum[:])}, strings.NewReader("hello")); artifactErr(err) != domain.ArtifactChecksum {
		t.Fatalf("checksum: %v", err)
	}
	if _, err := e.svc.StoreArtifact(t.Context(), at, app.ArtifactManifest{Name: "a.txt", Size: 3,
		SHA256: hex.EncodeToString(sum[:])}, strings.NewReader("hello")); artifactErr(err) != domain.ArtifactChecksum {
		t.Fatalf("longer body: %v", err)
	}
	if _, err := e.store(at, "big.txt", bytes.Repeat([]byte("x"), 11)); artifactErr(err) != domain.ArtifactFileTooLarge {
		t.Fatalf("file limit: %v", err)
	}
	if _, err := e.store(at, "a.txt", bytes.Repeat([]byte("a"), 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store(at, "b.txt", bytes.Repeat([]byte("b"), 6)); artifactErr(err) != domain.ArtifactAttemptTooLarge {
		t.Fatalf("attempt limit: %v", err)
	}
	if _, err := e.store(at, "b.txt", []byte("b")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store(at, "c.txt", []byte("c")); artifactErr(err) != domain.ArtifactTooManyFiles {
		t.Fatalf("file count: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(e.root, e.task))
	if len(entries) != 2 {
		t.Fatalf("refused files left on disk: %v", entries)
	}
	if u, err := e.svc.ArtifactStorage(t.Context()); err != nil || u.Bytes != 11 || u.Files != 2 || u.QuotaBytes != 100 {
		t.Fatalf("usage %+v %v", u, err)
	}
	e.svc.ArtifactLimits.Quota, e.svc.ArtifactLimits.MaxFiles = 12, 5
	if _, err := e.store(at, "d.txt", []byte("dd")); artifactErr(err) != domain.ArtifactQuotaExceeded {
		t.Fatalf("quota: %v", err)
	}
}

// AC: files without a row (a deleted task, an upload never committed) are swept after an hour; with a retention,
// older artifacts are deleted.
func TestArtifactsSweep(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	a, err := e.store(e.attempt(), "keep.md", []byte("# keep"))
	if err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(e.root, "gone-task", "orphan1")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{orphan, filepath.Join(e.root, e.task, a.ID)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := e.svc.SweepArtifacts(t.Context()); err != nil || n != 1 {
		t.Fatalf("sweep %d %v", n, err)
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan kept")
	}
	e.svc.ArtifactRetention = time.Nanosecond
	now := e.svc.Now().Add(time.Hour)
	e.svc.Now = func() time.Time { return now }
	if n, err := e.svc.SweepArtifacts(t.Context()); err != nil || n != 1 {
		t.Fatalf("retention sweep %d %v", n, err)
	}
	if u, _ := e.svc.ArtifactStorage(t.Context()); u.Files != 0 {
		t.Fatalf("retention kept %+v", u)
	}
}

// AC (KIN-131 review): stored, downloaded and deleted artifacts are audited; a resumed range or a revalidation is not
// another download (a member cannot flood the log); retention deletions are audited as the system's.
func TestArtifactsAudit(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &kindLog{}
	e.svc.Audit = log
	a, err := e.store(e.attempt(), "report.md", []byte("# Report, long enough to resume"))
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + e.task + "/artifacts/" + a.ID
	if resp, _ := e.get("viewer", path); resp.StatusCode != http.StatusOK {
		t.Fatalf("download %d", resp.StatusCode)
	}
	req := func(header, value string) int {
		r, _ := http.NewRequestWithContext(t.Context(), "GET", e.url+path, nil)
		r.Header.Set("X-User", "viewer")
		r.Header.Set(header, value)
		resp, err := e.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := req("Range", "bytes=10-"); c != http.StatusPartialContent {
		t.Fatalf("range %d", c)
	}
	if c := req("If-None-Match", `"`+a.SHA256+`"`); c != http.StatusNotModified {
		t.Fatalf("revalidation %d", c)
	}
	if n := log.count(app.KindArtifactDownloaded); n != 1 {
		t.Fatalf("downloads audited %d", n)
	}
	if log.count(app.KindArtifactStored) != 1 {
		t.Fatalf("stored not audited: %v", log.kinds)
	}
	e.svc.ArtifactRetention = time.Nanosecond
	now := e.svc.Now().Add(time.Hour)
	e.svc.Now = func() time.Time { return now }
	if _, err := e.svc.SweepArtifacts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if log.count(app.KindArtifactDeleted) != 1 {
		t.Fatalf("retention not audited: %v", log.kinds)
	}
}

// artifactRequest sends GET path as user with the headers (name, value pairs) and returns the status and body.
func (e *artifactEnv) artifactRequest(method, user, path string, headers ...string) (int, []byte) {
	e.t.Helper()
	r, _ := http.NewRequestWithContext(e.t.Context(), method, e.url+path, nil)
	r.Header.Set("X-User", user)
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	resp, err := e.client.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// AC (KIN-198): the audit follows what the response sends, not the request headers. A conditional that does not
// match or a range that does not start at 0 still sends the file, so each is one artifact.downloaded entry.
func TestArtifactDownloadHeaderBypassesAreAudited(t *testing.T) {
	t.Parallel()
	data := []byte("# Report, long enough to take a range of it")
	for name, headers := range map[string][]string{
		"non-matching If-None-Match": {"If-None-Match", `"nope"`},
		"old If-Modified-Since":      {"If-Modified-Since", "Mon, 02 Jan 2006 15:04:05 GMT"},
		"Range bytes=1-":             {"Range", "bytes=1-"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := artifactServer(t, domain.DefaultArtifactLimits())
			log := &kindLog{}
			e.svc.Audit = log
			a, err := e.store(e.attempt(), "report.md", data)
			if err != nil {
				t.Fatal(err)
			}
			code, body := e.artifactRequest("GET", "viewer", "/api/tasks/"+e.task+"/artifacts/"+a.ID, headers...)
			if code != http.StatusOK && code != http.StatusPartialContent || len(body) == 0 {
				t.Fatalf("download %d with %d bytes", code, len(body))
			}
			if n := log.count(app.KindArtifactDownloaded); n != 1 {
				t.Fatalf("downloads audited %d, want 1", n)
			}
		})
	}
}

// AC (KIN-198): a response that sends no file is no download: a matching If-None-Match (304), an unsatisfiable
// range (416) and a HEAD. A resumed range after an audited download of the same artifact by the same user is the
// same download (no flood); another user's range is their own download.
func TestArtifactDownloadsWithoutBytesOrResumedAreNotAudited(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &kindLog{}
	e.svc.Audit = log
	data := bytes.Repeat([]byte("0123456789"), 20)
	a, err := e.store(e.attempt(), "report.md", data)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + e.task + "/artifacts/" + a.ID
	if c, _ := e.artifactRequest("GET", "viewer", path, "If-None-Match", `"`+a.SHA256+`"`); c != http.StatusNotModified {
		t.Fatalf("revalidation %d", c)
	}
	if c, _ := e.artifactRequest("GET", "viewer", path, "Range", "bytes=5000-"); c != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable range %d", c)
	}
	if c, _ := e.artifactRequest("HEAD", "viewer", path); c != http.StatusOK {
		t.Fatalf("head %d", c)
	}
	if n := log.count(app.KindArtifactDownloaded); n != 0 {
		t.Fatalf("downloads audited %d without a byte sent", n)
	}
	if c, b := e.artifactRequest("GET", "viewer", path, "Range", "bytes=0-99"); c != http.StatusPartialContent || len(b) != 100 {
		t.Fatalf("first range %d %d", c, len(b))
	}
	if c, b := e.artifactRequest("GET", "viewer", path, "Range", "bytes=100-"); c != http.StatusPartialContent || len(b) != 100 {
		t.Fatalf("resumed range %d %d", c, len(b))
	}
	if n := log.count(app.KindArtifactDownloaded); n != 1 {
		t.Fatalf("downloads audited %d, want 1 for a download and its resume", n)
	}
	if c, _ := e.artifactRequest("GET", "owner", path, "Range", "bytes=100-"); c != http.StatusPartialContent {
		t.Fatalf("owner range %d", c)
	}
	if c, _ := e.artifactRequest("GET", "viewer", path); c != http.StatusOK {
		t.Fatalf("full download %d", c)
	}
	if n := log.count(app.KindArtifactDownloaded); n != 3 {
		t.Fatalf("downloads audited %d, want 3: another user's range and every full download count", n)
	}
}

// failingAudit refuses every entry.
type failingAudit struct{}

func (failingAudit) Record(context.Context, auditapp.Entry) error {
	return errors.New("audit log down")
}

// AC (KIN-198): a download that cannot be audited sends no byte of the file.
func TestArtifactDownloadIsRefusedWhenTheAuditFails(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	a, err := e.store(e.attempt(), "report.md", []byte("# secret report"))
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Audit = failingAudit{}
	for _, h := range [][]string{nil, {"If-None-Match", `"nope"`}, {"Range", "bytes=1-"}} {
		code, body := e.artifactRequest("GET", "viewer", "/api/tasks/"+e.task+"/artifacts/"+a.ID, h...)
		if code != http.StatusInternalServerError || bytes.Contains(body, []byte("secret")) {
			t.Fatalf("%v: %d %q, want 500 without the file", h, code, body)
		}
	}
}

// eventLog records the task events told to the notifier.
type eventLog struct {
	mu  sync.Mutex
	evs []app.TaskEvent
}

func (l *eventLog) TaskEvent(_ context.Context, _ domain.Task, e app.TaskEvent) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evs = append(l.evs, e)
	return nil
}

// AC (KIN-132, KIN-144 follow-up): a stored upload announces the returned file in its own transaction (the
// Telegram "artifact returned" notice); a refused one announces nothing.
func TestArtifactStoredAnnouncesTheFile(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &eventLog{}
	e.svc.Notifier = log
	a, err := e.store(e.attempt(), "report.md", []byte("# Report, long enough to type"))
	if err != nil {
		t.Fatal(err)
	}
	stale := e.attempt()
	stale.Fence++
	if _, err := e.store(stale, "other.md", []byte("# not current")); err == nil {
		t.Fatal("a stale attempt stored a file")
	}
	var got []app.TaskEvent
	for _, ev := range log.evs {
		if ev.Kind == app.EventArtifacts {
			got = append(got, ev)
		}
	}
	if len(got) != 1 || got[0].Count != 1 || len(got[0].Names) != 1 || got[0].Names[0] != a.Name || got[0].Seq != a.ID ||
		len(got[0].Artifacts) != 1 || got[0].Artifacts[0] != a.ID { // KIN-134: the bot sends the file by its id
		t.Fatalf("artifact events = %+v", got)
	}
}

// AC (KIN-132 review): a re-upload of the same file of the attempt (a retry after a lost response, a runner restart
// between the upload and its record) answers the stored artifact instead of storing a duplicate.
func TestArtifactReuploadIsIdempotent(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &eventLog{}
	e.svc.Notifier = log
	data := []byte("# Report, long enough to type")
	a, err := e.store(e.attempt(), "report.md", data)
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.store(e.attempt(), "report.md", data)
	if err != nil || again.ID != a.ID || again.Name != "report.md" {
		t.Fatalf("re-upload %+v %v", again, err)
	}
	other, err := e.store(e.attempt(), "report.md", []byte("# Another report, different bytes"))
	if err != nil || other.ID == a.ID || other.Name == "report.md" {
		t.Fatalf("a different file under the same name %+v %v", other, err)
	}
	if n := len(log.evs); n != 2 {
		t.Fatalf("notices %d", n)
	}
}
