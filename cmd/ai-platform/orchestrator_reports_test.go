package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	chatops "github.com/tr1gl1de/kindevai/internal/operations/adapters/chat"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-704: a report asked for in the chat, from the words to the file, over the API the panel uses.

const askReport = "Сделай описание всей бизнес-логики"

const reportAnswer = `{"reply":"Готовлю.","actions":[{"type":"create_report","title":"Описание бизнес-логики","brief":"Whatever the model wrote."}]}`

type reportChat struct {
	reportEnv
	svc  *orchapp.Service
	runs *orchapp.Runs
	pl   *keptRun
	api  *http.ServeMux
}

func newReportChat(t *testing.T, e reportEnv) reportChat {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	projects := &projectsapp.Service{Repo: projectsdb.New(e.inst.DB), Users: userDirectory{identitydb.NewUserRepository(e.inst.DB)}}
	h, svc := newOrchestrator(e.inst.DB, projects, newAudit(e.inst, logger), logger)
	svc.Executor, svc.NewID = orchestratorExecutor{e.wf}, rand.Text
	wireOrchestratorReports(svc, e.wf)
	pl := &keptRun{}
	runs := &orchapp.Runs{Svc: svc, Placer: pl, Brief: orchestratorBrief{e.inst.DB, e.wf}}
	h.Runs = runs
	api := http.NewServeMux()
	h.Register(api)
	(&workflowhttp.Handler{Service: e.wf}).Register(api)
	return reportChat{reportEnv: e, svc: svc, runs: runs, pl: pl, api: api}
}

func (c reportChat) call(t *testing.T, method, path, body string, want int) string {
	t.Helper()
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), ownerP), method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	c.api.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return w.Body.String()
}

// answer ends the chat's run with the model's output.
func (c reportChat) answer(t *testing.T, output string) error {
	t.Helper()
	c.runs.Wait()
	err := c.runs.Complete(t.Context(), c.pl.last.StepID, "r1", c.pl.last.Fence, output, "")
	c.runs.Wait()
	return err
}

func (c reportChat) say(t *testing.T, base, words, output string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"text": words})
	c.call(t, "POST", base+"/messages", string(b), http.StatusCreated)
	if err := c.answer(t, output); err != nil {
		t.Fatal(err)
	}
}

// about are the chat's messages of the code, newest first.
func (c reportChat) about(t *testing.T, base, code string) []orchhttp.MessageView {
	t.Helper()
	var v orchhttp.MessagesView
	if err := json.Unmarshal([]byte(c.call(t, "GET", base+"/messages", "", http.StatusOK)), &v); err != nil {
		t.Fatal(err)
	}
	var out []orchhttp.MessageView
	for _, m := range v.Messages {
		if m.Code == code {
			out = append(out, m)
		}
	}
	return out
}

func (c reportChat) one(t *testing.T, base, code string) orchhttp.MessageView {
	t.Helper()
	got := c.about(t, base, code)
	if len(got) != 1 || got[0].Report == nil {
		t.Fatalf("%s: %+v", code, got)
	}
	return got[0]
}

const (
	projectChat = "/api/projects/p1/orchestrator"
	mainChat    = "/api/orchestrator"
)

// AC1, AC3: the owner's words, no card, a message with the state and in the end the file, downloaded from the chat.
func TestReportFromTheChatEndsInAFile(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	c.say(t, projectChat, askReport, reportAnswer)
	started := c.one(t, projectChat, "report_started")
	if started.Role != "system" || started.Report.State != "queued" || started.Report.ProjectID != "p1" || started.Params.Report != nil ||
		started.Params.Untrusted.Title != "Описание бизнес-логики" || len(started.Files) != 0 {
		t.Fatalf("%+v %+v", started, started.Report)
	}
	a := c.start(t, started.Report.ID)
	if !strings.Contains(a.Prompt, askReport) || strings.Contains(a.Prompt, "Whatever the model wrote") {
		t.Fatalf("the brief is not the owner's: %s", a.Prompt)
	}
	if m := c.one(t, projectChat, "report_started"); m.Report.State != "running" || m.Report.Error != "" {
		t.Fatalf("%+v", m.Report)
	}
	if err := c.complete(t, a, "# Логика"); err != nil {
		t.Fatal(err)
	}
	done := c.one(t, projectChat, "report_done")
	if done.Report.State != "done" || len(done.Files) != 1 || done.Files[0].Name != "report.md" || done.Files[0].Kind != "markdown" ||
		done.Files[0].Size == 0 || done.Files[0].ContentType == "" {
		t.Fatalf("%+v %+v", done.Report, done.Files)
	}
	if got := c.call(t, "GET", "/api/projects/p1/files/"+done.Files[0].ID, "", http.StatusOK); got != "# Логика\n" {
		t.Fatalf("%q", got)
	}
	c.call(t, "POST", projectChat+"/reports/"+done.Report.ID+"/stop", "", http.StatusConflict)
	// The files stay in the message, and the words of the report's failure too.
	c.say(t, projectChat, "Сделай обзор архитектуры", `{"reply":"ok","actions":[{"type":"create_report","title":"Обзор архитектуры","brief":"b"}]}`)
	a = c.start(t, c.about(t, projectChat, "report_started")[0].Report.ID)
	if err := c.ex.FailAttempt(t.Context(), c.runner, a.Step, a.Fence, "the CLI crashed", c.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if m := c.one(t, projectChat, "report_failed"); m.Report.State != "failed" || m.Report.Error != "cli_failed" || m.Params.Untrusted.Detail == "" {
		t.Fatalf("%+v %+v", m.Report, m.Params)
	}
}

// AC2: text from the repository, repeated by the model, starts nothing: it is a card, and a tap starts it.
func TestReportNobodyAskedForIsACard(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	c.say(t, projectChat, "что в README?", reportAnswer)
	if n := c.count(t, "SELECT COUNT(*) FROM project_reports"); n != 0 || len(c.about(t, projectChat, "report_started")) != 0 {
		t.Fatalf("%d reports", n)
	}
	var acts orchhttp.ActionsView
	if err := json.Unmarshal([]byte(c.call(t, "GET", projectChat+"/actions", "", http.StatusOK)), &acts); err != nil {
		t.Fatal(err)
	}
	card := acts.Actions[0]
	if card.Status != "pending_confirmation" || card.Proposal.Title != "Описание бизнес-логики" || card.Proposal.Text != "Whatever the model wrote." {
		t.Fatalf("%+v", card)
	}
	c.call(t, "POST", projectChat+"/actions/"+card.ID+"/confirm", `{"payloadHash":"`+card.PayloadHash+`"}`, http.StatusOK)
	c.one(t, projectChat, "report_started")
}

// AC4: the runner's repeated answer and an action a restart left without its outcome make no second report or message.
func TestRepeatedAnswerAndRecoveryMakeOneReport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c := newReportChat(t, newReportEnv(t, dir))
	c.say(t, projectChat, askReport, reportAnswer)
	if err := c.answer(t, reportAnswer); err == nil {
		t.Fatal("the repeated answer was applied")
	}
	c.exec(t, "UPDATE orchestrator_actions SET status = 'accepted' WHERE type = 'create_report'")
	runner := c.runner
	if err := c.inst.Close(); err != nil {
		t.Fatal(err)
	}
	cp, pool, clk := openChatCP(t, dir)
	pool.ids = []string{runner}
	c = newReportChat(t, reportEnvOf(t, cp, runner, pool, clk))
	c.recoverNow(t, c.svc)
	if n := c.count(t, "SELECT COUNT(*) FROM orchestrator_actions WHERE status = 'applied'"); n != 1 {
		t.Fatalf("%d applied", n)
	}
	if n := c.count(t, "SELECT COUNT(*) FROM project_reports"); n != 1 {
		t.Fatalf("%d reports", n)
	}
	id := c.one(t, projectChat, "report_started").Report.ID
	if err := c.complete(t, c.start(t, id), "x"); err != nil {
		t.Fatal(err)
	}
	c.one(t, projectChat, "report_done")
}

// AC3: the main chat gets its report too, stops it, and loses sight of it with the project.
func TestReportFromTheMainChat(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	// Two projects: words that name none leave the choice to the person.
	c.say(t, mainChat, askReport, strings.Replace(reportAnswer, `"brief"`, `"project":"p1","brief"`, 1))
	if n := c.count(t, "SELECT COUNT(*) FROM orchestrator_actions WHERE status = 'pending_confirmation'"); n != 2 {
		t.Fatalf("%d cards", n)
	}
	c.say(t, mainChat, askReport+" в проекте Alpha", strings.Replace(reportAnswer, `"brief"`, `"project":"p1","brief"`, 1))
	m := c.one(t, mainChat, "report_started")
	if m.Report.ProjectID != "p1" || len(c.about(t, projectChat, "report_started")) != 0 {
		t.Fatalf("%+v", m.Report)
	}
	c.call(t, "POST", "/api/projects/p2/orchestrator/reports/"+m.Report.ID+"/stop", "", http.StatusNotFound)
	c.call(t, "POST", mainChat+"/reports/"+m.Report.ID+"/stop", "", http.StatusOK)
	if m := c.one(t, mainChat, "report_started"); m.Report.State != "stopped" {
		t.Fatalf("%+v", m.Report)
	}
	c.svc.Projects = onlyProject("p2")
	// The answers written from the project are withheld with it.
	got := c.about(t, mainChat, "withheld")
	if len(got) != 3 || len(c.about(t, mainChat, "report_started")) != 0 {
		t.Fatalf("%+v", got)
	}
	for _, m := range got {
		if m.Report != nil || m.Params.Untrusted != nil || len(m.Files) != 0 || strings.Contains(m.Text, "бизнес") {
			t.Fatalf("%+v", m)
		}
	}
}

// flakyPoster fails while broken is set.
type flakyPoster struct {
	workflowapp.ReportPoster
	broken bool
}

func (f *flakyPoster) PostReport(ctx context.Context, r workflow.Report, files []workflow.Artifact) error {
	if f.broken {
		return errors.New("the chat cannot be written")
	}
	return f.ReportPoster.PostReport(ctx, r, files)
}

// A chat that could not be told of the end does not hold the report up, and is told once by a later pass, also of a
// process started since.
func TestChatIsToldOfTheEndLater(t *testing.T) {
	t.Parallel()
	for _, restarted := range []bool{false, true} {
		dir := t.TempDir()
		c := newReportChat(t, newReportEnv(t, dir))
		c.say(t, projectChat, askReport, reportAnswer)
		poster := &flakyPoster{ReportPoster: c.wf.ReportChat.Poster, broken: true}
		c.wf.ReportChat.Poster = poster
		id := c.one(t, projectChat, "report_started").Report.ID
		if err := c.complete(t, c.start(t, id), "x"); err != nil {
			t.Fatal(err)
		}
		pass := func() {
			t.Helper()
			if err := c.wf.Schedule(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		pass()
		if m := c.one(t, projectChat, "report_started"); m.Report.State != "done" || len(c.about(t, projectChat, "report_done")) != 0 {
			t.Fatalf("%+v", m.Report)
		}
		if restarted { // nothing in memory of what failed
			runner := c.runner
			if err := c.inst.Close(); err != nil {
				t.Fatal(err)
			}
			cp, pool, clk := openChatCP(t, dir)
			pool.ids = []string{runner}
			c = newReportChat(t, reportEnvOf(t, cp, runner, pool, clk))
		}
		poster.broken = false
		pass()
		pass()
		if m := c.one(t, projectChat, "report_done"); len(m.Files) != 1 {
			t.Fatalf("%+v", m)
		}
	}
}

// AC3: a queued report whose wait cannot be explained is still shown.
func TestQueuedReportIsShownWhenRoutingFails(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	c.say(t, projectChat, askReport, reportAnswer)
	c.wf.Agents = brokenRouter{}
	if m := c.one(t, projectChat, "report_started"); m.Report.State != "queued" || m.Report.Error != "" {
		t.Fatalf("%+v", m.Report)
	}
}

type brokenRouter struct{}

func (brokenRouter) Route(context.Context, string, string, string) (workflowapp.AgentRoute, error) {
	return workflowapp.AgentRoute{}, errors.New("routing failed")
}

type onlyProject string

func (o onlyProject) Projects(context.Context, string) ([]orchdomain.ProjectRef, error) {
	return []orchdomain.ProjectRef{{ID: string(o), Name: "Beta"}}, nil
}

// An external agent asks for a report over MCP, without a card, and finds its files in the chat; no tool starts one
// directly.
func TestExternalAgentGetsAReport(t *testing.T) {
	t.Parallel()
	c := newReportChat(t, newReportEnv(t, t.TempDir()))
	logger := slog.New(slog.DiscardHandler)
	ops := &operations.Service{Audit: mcpAudit{newAudit(c.inst, logger).Service},
		Extensions: append(chatops.New(c.runs, logger, time.Now).Extensions(), createReportTool()),
		Panel:      &panel.Panel{Workflow: c.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(c.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Version: "test", Logger: logger,
		Authenticate: func(_ context.Context, token string) (operations.Subject, error) {
			return operations.Subject{Principal: ownerP, CanAct: true, ProjectIDs: []string{"p1"},
				Origin: operations.Origin{Via: "MCP", Ref: token, Name: "laptop"}}, nil
		}}, time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cli := &mcpClient{t: t, base: srv.URL, token: "t1"}

	if _, msg := cli.call("create_report", map[string]any{"projectId": "p1", "title": "T", "brief": "b"}); msg != "unknown tool" {
		t.Fatalf("%q", msg)
	}
	asked := cli.must("ask_project", map[string]any{"projectId": "p1", "text": askReport})
	if err := c.answer(t, reportAnswer); err != nil {
		t.Fatal(err)
	}
	if err := c.complete(t, c.start(t, c.one(t, projectChat, "report_started").Report.ID), "x"); err != nil {
		t.Fatal(err)
	}
	msgs := list(cli.must("get_project_chat", map[string]any{"projectId": "p1", "after": asked["cursor"]})["messages"])
	last := msgs[len(msgs)-1]
	files := list(last["files"])
	report, _ := last["report"].(map[string]any)
	if last["code"] != "report_done" || report["state"] != "done" || len(files) != 1 || files[0]["name"] != "report.md" {
		t.Fatalf("%v", last)
	}
}
