package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type orchAllow struct{}

func (orchAllow) CanManage(context.Context, string, string) (bool, error) { return true, nil }

func TestFinishPosterWritesOncePerKeyAsPlainText(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &orchapp.Service{Repo: orchdb.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: orchAllow{}, Tasks: orchestratorTasks{d}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	var poster workflowapp.ChatPoster = orchestratorFinishPoster{svc}
	task := workflowdomain.Task{ID: "t1", ProjectID: "p1", Title: "Add login"}
	note := workflowapp.FinishNote{Kind: workflowapp.EventMerged, Seq: "v3", PullRequest: 7,
		Summary: "done\x1b[31m red " + strings.Repeat("x", workflowdomain.MaxSummary*2)}
	for range 2 { // a replayed use case
		if err := poster.PostFinish(ctx, task, note); err != nil {
			t.Fatal(err)
		}
	}
	if err := poster.PostFinish(ctx, task, workflowapp.FinishNote{Kind: workflowapp.EventFailed, Seq: "v4"}); err != nil {
		t.Fatal(err)
	}
	msgs, _, err := svc.Messages(ctx, auth.Principal{UserID: "u"}, "p1", 0, 10)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("messages %d %v", len(msgs), err)
	}
	var merged string
	for _, m := range msgs {
		if m.Role != "system" {
			t.Fatalf("role %s", m.Role)
		}
		if strings.Contains(m.Text, "PR #7") {
			merged = m.Text
		}
	}
	// KIN-572: the same notice as a code and parameters; the free text only under untrusted.
	want := map[orchdomain.NoticeCode]int{orchdomain.NoticeTaskMerged: 7, orchdomain.NoticeTaskFailed: 0}
	for _, m := range msgs {
		n := m.Notice
		pr, ok := want[n.Code]
		if !ok || n.Params.TaskID != "t1" || n.Params.PullRequest != pr || n.Params.Untrusted == nil || n.Params.Untrusted.Title != "Add login" ||
			strings.ContainsRune(n.Params.Untrusted.Summary, 0x1b) || len([]rune(n.Params.Untrusted.Summary)) > orchdomain.MaxNoticeSummary {
			t.Fatalf("notice %+v", n)
		}
		delete(want, n.Code)
	}
	if merged == "" || strings.ContainsRune(merged, 0x1b) || len([]rune(merged)) > workflowdomain.MaxSummary+100 {
		t.Fatalf("rendering %q", merged[:min(len(merged), 80)])
	}
	assertNoRows(t, d)
}

// KIN-572: tasks are looked up in one query that only answers for the project asked about.
func TestOrchestratorTasksInProjectIgnoresForeignAndUnknownIDs(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES
			('t1','p1','One','RUNNING','x','x',1), ('t2','p1','Two','CREATED','x','x',1), ('other','p2','Secret','RUNNING','x','x',1)`,
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := orchestratorTasks{d}.InProject(t.Context(), "p1", []string{"t2", "other", "KIN-12", "t1", `"]`}, nil)
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, r := range got {
		if r != (orchdomain.TaskRef{ID: "t1", Title: "One", State: "RUNNING"}) && r != (orchdomain.TaskRef{ID: "t2", Title: "Two", State: "CREATED"}) {
			t.Fatalf("%+v", r)
		}
	}
}

// KIN-572: a task is also found by the action id it was created with, in the project asked about only.
func TestOrchestratorTasksInProjectFindsByCreatingAction(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version, request_key) VALUES
			('t1','p1','One','RUNNING','x','x',1,NULL), ('t3','p1','Three','RUNNING','x','x',1,'act1'),
			('t4','p1','Four','RUNNING','x','x',1,'form-key'), ('other','p2','Secret','RUNNING','x','x',1,'act2')`,
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := orchestratorTasks{d}.InProject(t.Context(), "p1", nil, []string{"act1", "act2"})
	if err != nil || len(got) != 1 || got[0] != (orchdomain.TaskRef{ID: "t3", Title: "Three", State: "RUNNING", RequestKey: "act1"}) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestFinishKindsHaveNoticeCodes(t *testing.T) {
	t.Parallel()
	for kind, want := range map[workflowapp.TaskEventKind]orchdomain.NoticeCode{
		workflowapp.EventMerged: orchdomain.NoticeTaskMerged, workflowapp.EventCompleted: orchdomain.NoticeTaskCompleted,
		workflowapp.EventFailed: orchdomain.NoticeTaskFailed, workflowapp.EventPROpened: orchdomain.NoticePROpened, "something new": "",
	} {
		if got := finishNotice(workflowdomain.Task{ID: "t1"}, workflowapp.FinishNote{Kind: kind}).Code; got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

func assertNoRows(t *testing.T, d *sql.DB) {
	t.Helper()
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM orchestrator_messages WHERE idem_key IS NULL").Scan(&n); err != nil || n != 0 {
		t.Fatalf("typed messages %d %v", n, err)
	}
}
