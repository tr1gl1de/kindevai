package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-250): run with an agent, a card's task's planner gets the card's files through the plan chat's delivery
// path — execution.assign lists them (the token added right before sending) and the runner downloads exactly them
// while the attempt is current; the prompt says so.
func TestCardFilesReachTheCardTasksPlanner(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, _ := chatCP(t, t.TempDir())
	logger := slog.New(slog.DiscardHandler)
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, logger)
	if err != nil {
		t.Fatal(err)
	}
	trk := &trackerapp.Service{Repo: trackerdb.New(cp.inst.DB), Tx: db.Transactor{DB: cp.inst.DB}, Now: time.Now}
	wireCardAttachments(trk, cp.wf, cp.inst)
	mux := http.NewServeMux()
	files.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx := t.Context()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, q := range []string{
		"INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES ('c1', 'p1', 'To do', 0, 'todo', '" + now + "')",
		"INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at) VALUES ('card1', 'p1', 1, 'c1', 'a', 'Login', '" + now + "', '" + now + "')",
	} {
		if _, err := cp.inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	spec := []byte("# Login spec\nUse SSO.\n")
	stored, release, err := trk.Intake.Receive(ctx, "owner1", "card1", "f1", "spec.md", bytes.NewReader(spec))
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := trk.AttachmentRows.CreateAttachment(ctx, tracker.Attachment{ID: "f1", IssueID: "card1", UploadedBy: "owner1",
		Name: stored.Name, Size: stored.Size, ContentType: stored.ContentType, Kind: stored.Kind, SHA256: stored.SHA256,
		CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	task, err := cp.wf.CreateTaskAs(ctx, ownerP, "p1", "Add a login endpoint")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.inst.DB.ExecContext(ctx, "UPDATE tasks SET local_issue_id = 'card1' WHERE id = ?", task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.StartPlanning(ctx, ownerP, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, cp, runnerID)
	if len(a.Attachments) != 1 || a.Attachments[0].ID != "f1" || a.Attachments[0].Kind != "text" || a.Attachments[0].Token != "" ||
		!strings.Contains(a.Prompt, "carries 1 attached file") {
		t.Fatalf("planner assign attachments %+v", a.Attachments)
	}
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(ctx, runnerID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	body, err := cp.channel.Prepare(ctx, runnerID, cmds[len(cmds)-1])
	if err != nil {
		t.Fatal(err)
	}
	var sent protocol.Assign
	if err := json.Unmarshal(body, &sent); err != nil || sent.Attachments[0].Token == "" {
		t.Fatalf("sent %s %v", body, err)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+protocol.AttachmentPath+"f1", nil)
	req.Header.Set("Authorization", "Bearer "+sent.Attachments[0].Token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, spec) {
		t.Fatalf("download %d %q", resp.StatusCode, got)
	}
}
