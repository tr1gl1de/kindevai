package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// entryLog records the audit entries.
type entryLog struct {
	mu      sync.Mutex
	entries []auditapp.Entry
}

func (l *entryLog) Record(_ context.Context, e auditapp.Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, e)
	return nil
}

func (l *entryLog) subjects(kind string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, e := range l.entries {
		if e.Kind == kind {
			out = append(out, e.ProjectID+"/"+e.Subject)
		}
	}
	return strings.Join(out, " ")
}

func current(context.Context) error { return nil }

func (e *artifactEnv) storeFile(project, name, data string) (domain.Artifact, error) {
	return e.svc.StoreProjectFile(e.t.Context(), app.ProjectFile{ProjectID: project, Name: name, Data: []byte(data),
		Attempt: app.ArtifactAttempt{Runner: "r1", Step: "report:" + project, Fence: 1}, Current: current})
}

// AC (KIN-699): a project's file is stored without a task, listed and downloaded with the artifacts' headers and audit by
// whoever may manage AI in the project; for anyone else it does not exist. Tasks and projects do not see each other's.
func TestProjectFilesStoreListDownload(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &entryLog{}
	e.svc.Audit = log
	const body = "# Logic\n<script>x</script>"
	first, err := e.storeFile("p1", "../logic.md", body)
	if err != nil || first.Name != "logic.md" || first.Kind != domain.ArtifactMarkdown || first.TaskID != "" || first.ProjectID != "p1" {
		t.Fatalf("store %+v %v", first, err)
	}
	if again, err := e.storeFile("p1", "logic.md", body); err != nil || again.ID != first.ID {
		t.Fatalf("stored twice: %+v %v", again, err)
	}
	second, err := e.storeFile("p1", "logic.md", "# Other")
	if err != nil || second.Name != "logic (2).md" {
		t.Fatalf("second %+v %v", second, err)
	}
	taskFile, err := e.store(e.attempt(), "task.md", []byte("# Task"))
	if err != nil || taskFile.ProjectID != "p1" {
		t.Fatalf("task artifact %+v %v", taskFile, err)
	}
	if fi, err := os.Stat(filepath.Join(e.root, "p1", first.ID)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("stored file %v %v", fi, err)
	}

	const base = "/api/projects/p1/files"
	for _, u := range []string{"owner", "admin"} {
		var list ProjectFileListView
		if c := e.do(u, "GET", base, "", &list); c != http.StatusOK || len(list.Files) != 2 {
			t.Fatalf("%s list %d %+v", u, c, list)
		}
		resp, got := e.get(u, base+"/"+first.ID)
		h := resp.Header
		if resp.StatusCode != http.StatusOK || string(got) != body || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") ||
			h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("%s download %d %v", u, resp.StatusCode, h)
		}
	}
	for _, u := range []string{"member", "viewer", "outsider"} {
		for _, path := range []string{base, base + "/" + first.ID} {
			if c := e.do(u, "GET", path, "", nil); c != http.StatusNotFound {
				t.Errorf("%s %s: %d, want 404", u, path, c)
			}
		}
	}
	for what, path := range map[string]string{
		"another project's file":        "/api/projects/p2/files/" + first.ID,
		"a task's artifact":             base + "/" + taskFile.ID,
		"an unknown file":               base + "/nope",
		"a project file through a task": "/api/tasks/" + e.task + "/artifacts/" + first.ID,
	} {
		for _, u := range []string{"admin", "outsider"} {
			if c := e.do(u, "GET", path, "", nil); c != http.StatusNotFound {
				t.Errorf("%s as %s: %d, want 404", what, u, c)
			}
		}
	}
	var task ArtifactListView
	if c := e.do("owner", "GET", "/api/tasks/"+e.task+"/artifacts", "", &task); c != http.StatusOK || len(task.Groups) != 1 ||
		len(task.Groups[0].Artifacts) != 1 || task.Groups[0].Artifacts[0].ID != taskFile.ID {
		t.Fatalf("task list %d %+v", c, task)
	}
	if got, want := log.subjects(app.KindArtifactStored), "p1/project:p1 p1/project:p1 p1/task:"+e.task; got != want {
		t.Errorf("stored audit %q, want %q", got, want)
	}
	if got, want := log.subjects(app.KindArtifactDownloaded), "p1/project:p1 p1/project:p1"; got != want {
		t.Errorf("download audit %q, want %q", got, want)
	}
}

// AC (KIN-699): project files count against the one quota, and a file is refused, leaving nothing behind, when its run
// is over (before or while storing), its project is unknown or a limit is reached.
func TestProjectFilesRefused(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.ArtifactLimits{MaxFileBytes: 10, MaxAttemptBytes: 15, MaxFiles: 5, Quota: 20})
	if _, err := e.store(e.attempt(), "a.txt", []byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.storeFile("p1", "b.txt", "12345678"); err != nil {
		t.Fatal(err)
	}
	if u, err := e.svc.ArtifactStorage(t.Context()); err != nil || u.Bytes != 18 || u.Files != 2 {
		t.Fatalf("usage %+v %v", u, err)
	}
	for want, data := range map[string]string{domain.ArtifactQuotaExceeded: "123", domain.ArtifactFileTooLarge: "01234567890",
		domain.ArtifactAttemptTooLarge: "12345678", domain.ArtifactEmpty: ""} {
		if _, err := e.storeFile("p1", "c.txt", data); artifactErr(err) != want {
			t.Errorf("%q: %v, want %s", data, err, want)
		}
	}
	if _, err := e.storeFile("nope", "c.txt", "1"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	for _, allowed := range []int{0, 1} { // over at once; stopped while the file was being stored
		n := 0
		_, err := e.svc.StoreProjectFile(t.Context(), app.ProjectFile{ProjectID: "p1", Name: "d.txt", Data: []byte("1"),
			Attempt: app.ArtifactAttempt{Runner: "r1", Step: "report:x", Fence: 1}, Current: func(context.Context) error {
				if n++; n > allowed {
					return domain.ErrStaleFence
				}
				return nil
			}})
		if !errors.Is(err, domain.ErrStaleFence) {
			t.Errorf("a run over after %d checks: %v", allowed, err)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(e.root, "*", "*")); len(files) != 2 {
		t.Errorf("refused files left on disk: %v", files)
	}
}

// AC (KIN-699): project files fall under the artifacts' retention, and go with their project: the rows at once, the
// files with the sweep.
func TestProjectFilesRetentionAndProjectDeletion(t *testing.T) {
	t.Parallel()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	log := &entryLog{}
	e.svc.Audit = log
	kept, err := e.storeFile("p1", "old.md", "# Old")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.SweepArtifacts(t.Context()); err != nil || n != 0 {
		t.Fatalf("a live file was swept: %d %v", n, err)
	}
	e.svc.ArtifactRetention = time.Hour
	now := e.svc.Now().Add(2 * time.Hour)
	e.svc.Now = func() time.Time { return now }
	if n, err := e.svc.SweepArtifacts(t.Context()); err != nil || n != 1 {
		t.Fatalf("retention sweep %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(e.root, "p1", kept.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired file kept: %v", err)
	}
	if got := log.subjects(app.KindArtifactDeleted); got != "p1/project:p1" {
		t.Errorf("deletion audit %q", got)
	}

	e.svc.ArtifactRetention = 0
	exec := func(q string) {
		t.Helper()
		if _, err := e.svc.Tx.(db.Transactor).DB.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO projects(id, slug, name, created_at) VALUES ('p2', 'beta', 'Beta', 'x')")
	gone, err := e.storeFile("p2", "gone.md", "# Gone")
	if err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM projects WHERE id = 'p2'")
	if _, err := e.svc.Repo.(*sqlite.Repository).AgentArtifact(t.Context(), gone.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("row after the project's deletion: %v", err)
	}
	path := filepath.Join(e.root, "p2", gone.ID)
	old := now.Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.SweepArtifacts(t.Context()); err != nil || n != 1 {
		t.Fatalf("orphan sweep %d %v", n, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file outlived its project: %v", err)
	}
}
