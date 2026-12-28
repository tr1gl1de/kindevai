package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	artifactops "github.com/tr1gl1de/kindevai/internal/operations/adapters/artifacts"
	chatops "github.com/tr1gl1de/kindevai/internal/operations/adapters/chat"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
)

// KIN-708: the whole errand of an external agent (KIN-697): it asks the project chat for a report over MCP, follows the
// run and gets the file, both in parts and over HTTP. The Runner and the models are faked, the rest is the served code.
func TestExternalAgentOrdersAReportAndDownloadsIt(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	logger := slog.New(slog.DiscardHandler)
	files := artifactops.New(c.wf)
	ops := &operations.Service{Audit: mcpAudit{newAudit(c.inst, logger).Service},
		Extensions: append(chatops.New(c.runs, logger, time.Now).Extensions(), files.Extensions()...),
		Panel:      &panel.Panel{Workflow: c.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(c.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Version: "test", Logger: logger,
		Files: mcpFiles(files, &workflowhttp.Handler{Service: c.wf, Logger: logger}),
		Authenticate: func(_ context.Context, token string) (operations.Subject, error) {
			return operations.Subject{Principal: ownerP, CanAct: true, ProjectIDs: []string{"p1"},
				Origin: operations.Origin{Via: "MCP", Ref: token, Name: "laptop"}}, nil
		}}, time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cli := &mcpClient{t: t, base: srv.URL, token: "t1"}

	asked := cli.must("ask_project", map[string]any{"projectId": "p1", "text": askReport})
	if err := c.answer(t, reportAnswer); err != nil {
		t.Fatal(err)
	}
	// about is the chat's one message of the code after the question.
	about := func(code string) map[string]any {
		t.Helper()
		chat := cli.must("get_project_chat", map[string]any{"projectId": "p1", "after": asked["cursor"]})
		for _, card := range list(chat["cards"]) {
			if card["status"] != string(orchdomain.StatusApplied) {
				t.Fatalf("a report waited for a tap: %v", card)
			}
		}
		for _, m := range list(chat["messages"]) {
			if m["code"] == code {
				return m
			}
		}
		t.Fatalf("no %s in %v", code, chat)
		return nil
	}
	report := about("report_started")["report"].(map[string]any)
	a := c.start(t, report["id"].(string))
	if got := about("report_started")["report"].(map[string]any)["state"]; got != "running" {
		t.Fatalf("state %v", got)
	}
	if err := c.complete(t, a, "# Logic"); err != nil {
		t.Fatal(err)
	}
	made := list(about("report_done")["files"])
	if len(made) != 1 || made[0]["name"] != "report.md" {
		t.Fatalf("files %v", made)
	}
	id := made[0]["id"].(string)
	if got := list(cli.must("list_artifacts", map[string]any{"projectId": "p1"})["artifacts"]); len(got) != 1 || got[0]["id"] != id {
		t.Fatalf("listed %v", got)
	}
	if text, _ := cli.readAll(id); text != "# Logic\n" {
		t.Fatalf("read %q", text)
	}
	if resp, body := cli.fetch("GET", id, nil); resp.StatusCode != http.StatusOK || string(body) != "# Logic\n" {
		t.Fatalf("GET = %d %q", resp.StatusCode, body)
	}
}
