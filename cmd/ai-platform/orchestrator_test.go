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
	if merged == "" || strings.ContainsRune(merged, 0x1b) || len([]rune(merged)) > workflowdomain.MaxSummary+100 {
		t.Fatalf("rendering %q", merged[:min(len(merged), 80)])
	}
	assertNoRows(t, d)
}

func assertNoRows(t *testing.T, d *sql.DB) {
	t.Helper()
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM orchestrator_messages WHERE idem_key IS NULL").Scan(&n); err != nil || n != 0 {
		t.Fatalf("typed messages %d %v", n, err)
	}
}
