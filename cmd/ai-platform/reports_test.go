package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/scan"
	workspaceapp "github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/runnerfiles"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// reportEnv is a Control Plane with one runner that runs chat turns, and the files a report ends in.
type reportEnv struct {
	*controlPlane
	runner string
	pool   *onePool
	clk    *testClock
	files  *runnerfiles.Handler
	ex     runnerExecutions
}

func newReportEnv(t *testing.T, dataDir string) reportEnv {
	t.Helper()
	cp, runnerID, pool, clk := chatCP(t, dataDir)
	advertise(t, cp, runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat, protocol.CapabilityTools)...)
	return reportEnvOf(t, cp, runnerID, pool, clk)
}

func reportEnvOf(t *testing.T, cp *controlPlane, runnerID string, pool *onePool, clk *testClock) reportEnv {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, logger)
	if err != nil {
		t.Fatal(err)
	}
	wireArtifacts(cp.wf, cp.inst, artifactConfig{Limits: workflow.DefaultArtifactLimits()}, cp.channel, files, nil)
	cp.wf.Runners = chatPool{pool}
	return reportEnv{controlPlane: cp, runner: runnerID, pool: pool, clk: clk, files: files, ex: runnerExecutions{cp.wf}}
}

func (e reportEnv) ask(t *testing.T) workflow.Report {
	t.Helper()
	r, _, err := e.wf.CreateReport(t.Context(), ownerP, workflowapp.NewReport{ProjectID: "p1", Title: "Business logic", Brief: "Describe all of it."})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// start schedules and returns the last assignment, which must be the report's.
func (e reportEnv) start(t *testing.T, id string) protocol.Assign {
	t.Helper()
	if err := e.wf.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, e.controlPlane, e.runner)
	if a.Step != "report_"+id {
		t.Fatalf("assigned %+v", a)
	}
	return a
}

func (e reportEnv) view(t *testing.T, id string) workflowapp.ReportView {
	t.Helper()
	v, err := e.wf.Report(t.Context(), ownerP, id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (e reportEnv) complete(t *testing.T, a protocol.Assign, result string) error {
	t.Helper()
	_, err := e.ex.CompleteAttemptWithReport(t.Context(), e.runner, a.Step, a.Fence, e.clk.Now(), &protocol.AgentReport{Model: "opus",
		Result: result, Usage: &protocol.AgentUsage{InputTokens: 10, OutputTokens: 5}})
	return err
}

func (e reportEnv) file(t *testing.T, id string) string {
	t.Helper()
	d, err := e.wf.OpenProjectFile(t.Context(), ownerP, "p1", id)
	if err != nil {
		t.Fatal(err)
	}
	defer d.File.Close()
	b, err := io.ReadAll(d.File)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (e reportEnv) audited(t *testing.T, kind string) map[string]string {
	t.Helper()
	var raw string
	if err := e.inst.DB.QueryRowContext(t.Context(), "SELECT details FROM audit_events WHERE kind = ? ORDER BY id DESC LIMIT 1", kind).Scan(&raw); err != nil {
		t.Fatalf("audit %s: %v", kind, err)
	}
	var d map[string]string
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// KIN-701 AC1, AC2, AC5: a report goes to the runner as a chat turn does (read only, no scope, no tests, its own caps),
// takes a slot, and its final answer becomes a Markdown file of the project; tokens are kept and audited.
func TestReportRunsReadOnlyAndEndsInAFile(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	r := e.ask(t)
	a := e.start(t, r.ID)
	if a.Role != protocol.RoleChat || len(a.Scope) != 0 || a.TestCommand != "" || a.BypassPermissions || a.Resume != "" || a.Merge ||
		a.Adapter != "claude" || a.Repository != "acme/app" || a.Task != protocol.ProjectReportTask("p1") || a.Task == protocol.ProjectChatTask("p1") ||
		a.MaxTokens != workflow.DefaultReportTokens || a.TimeoutSec != int64(workflow.DefaultReportTimeout/time.Second) {
		t.Fatalf("assign %+v", a)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportRunning || v.RunnerID != e.runner {
		t.Fatalf("running %+v", v)
	}
	if err := e.complete(t, a, "# Logic\n\nkey AKIAIOSFODNN7EXAMPLE"); err != nil {
		t.Fatal(err)
	}
	v := e.view(t, r.ID)
	if v.State != workflow.ReportDone || len(v.Files) != 1 || v.Files[0].Name != "report.md" || v.Files[0].Kind != workflow.ArtifactMarkdown ||
		v.Usage.InputTokens != 10 {
		t.Fatalf("done %+v", v)
	}
	if got := e.file(t, v.Files[0].ID); !strings.HasPrefix(got, "# Logic\n") || strings.Contains(got, "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("file %q", got)
	}
	if fs, err := e.wf.ProjectFiles(t.Context(), ownerP, "p1"); err != nil || len(fs) != 1 {
		t.Fatalf("project files %v %v", fs, err)
	}
	if d := e.audited(t, workflowapp.KindReportFinished); d["inputTokens"] != "10" || d["outputTokens"] != "5" || d["files"] != "1" {
		t.Fatalf("audit %v", d)
	}
}

// KIN-701 AC2: a run that changed files is stopped and leaves nothing.
func TestReportThatChangedFilesFails(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	r := e.ask(t)
	a := e.start(t, r.ID)
	if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, "a.md", "x", false); err != nil {
		t.Fatal(err)
	}
	scope := runnerScope{apv: e.approvals, wf: e.wf}
	if err := scope.CheckChanges(t.Context(), e.runner, a.Step, a.Fence, protocol.WorkspaceChanges{}); err != nil {
		t.Fatalf("no changes: %v", err)
	}
	if err := scope.CheckChanges(t.Context(), e.runner, a.Step, a.Fence, protocol.WorkspaceChanges{FilesTotal: 1}); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportFailed || v.Error != workflow.ReportErrChangedFiles || len(v.Files) != 0 {
		t.Fatalf("report %+v", v)
	}
	if err := e.complete(t, a, "late"); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("late: %v", err)
	}
}

// KIN-701 AC4: the panel's restart keeps the report, its saved documents and the run; a result after a stop is dropped,
// and a retry runs under a new token.
func TestReportSurvivesARestartAndDropsALateResult(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	e := newReportEnv(t, dir)
	r := e.ask(t)
	a := e.start(t, r.ID)
	ctx := t.Context()
	if _, err := e.wf.SaveReportDocument(ctx, a.Step, e.runner, a.Fence, "logic.md", "# One\n", false); err != nil {
		t.Fatal(err)
	}
	token := e.files.Signer.SignReport(e.runner, a.Step, a.Fence)
	if err := e.inst.Close(); err != nil {
		t.Fatal(err)
	}

	cp, pool, clk := openChatCP(t, dir)
	pool.ids = []string{e.runner}
	e = reportEnvOf(t, cp, e.runner, pool, clk)
	if g, err := e.files.Signer.VerifyReport(token); err != nil || g.Step != a.Step {
		t.Fatalf("the run's token after a restart: %+v %v", g, err)
	}
	if err := e.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.wf.ReconcileRunner(ctx, e.runner, []workflowapp.AttemptReport{{StepID: a.Step, Fence: a.Fence, Running: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.wf.SaveReportDocument(ctx, a.Step, e.runner, a.Fence, "logic.md", "two\n", true); err != nil {
		t.Fatal(err)
	}
	if err := e.complete(t, a, "Saved."); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportDone || len(v.Files) != 1 || e.file(t, v.Files[0].ID) != "# One\ntwo\n" {
		t.Fatalf("after a restart %+v", v)
	}

	second := e.ask(t)
	b := e.start(t, second.ID)
	if _, err := e.wf.StopReport(ctx, ownerP, second.ID); err != nil {
		t.Fatal(err)
	}
	cmds, err := runnersdb.New(e.inst.DB).CommandsAfter(ctx, e.runner, 0, 100)
	if err != nil || cmds[len(cmds)-1].Kind != protocol.CommandCancel {
		t.Fatalf("the CLI is stopped: %v %v", cmds, err)
	}
	if err := e.complete(t, b, "# Late"); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("late: %v", err)
	}
	if v := e.view(t, second.ID); v.State != workflow.ReportStopped || len(v.Files) != 0 {
		t.Fatalf("stopped %+v", v)
	}
	if _, err := e.wf.RetryReport(ctx, ownerP, second.ID); err != nil {
		t.Fatal(err)
	}
	if again := e.start(t, second.ID); again.Fence != b.Fence+1 {
		t.Fatalf("retry fence %d after %d", again.Fence, b.Fence)
	}
	if err := e.complete(t, b, "# Late"); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("the old run after a retry: %v", err)
	}
}

// brokenFiles is a full or unwritable disk.
type brokenFiles struct{ workflowapp.AttachmentFiles }

func (brokenFiles) Write(context.Context, string, string, io.Reader, int64) (int64, string, error) {
	return 0, "", errors.New("no space left on device")
}

// slowUpload is an upload outside any transaction that has come as far as the storage's usage.
type slowUpload struct {
	workflowapp.ArtifactRepository
	reached chan struct{}
}

func (u slowUpload) AttemptArtifacts(ctx context.Context, step string, fence int64) ([]workflow.Artifact, error) {
	if step == "upload" {
		return nil, nil
	}
	return u.ArtifactRepository.AttemptArtifacts(ctx, step, fence)
}

func (u slowUpload) ArtifactUsage(ctx context.Context) (int64, int64, error) {
	if ctx.Value(uploading{}) != nil {
		close(u.reached)
	}
	return u.ArtifactRepository.ArtifactUsage(ctx)
}

type uploading struct{}

// KIN-701: a report stores its files inside a transaction, which holds the only connection. An upload that waits for that
// connection must not keep the report from ending: neither would ever go on.
func TestReportEndsWhileAnUploadWaitsForTheDatabase(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	r := e.ask(t)
	a := e.start(t, r.ID)
	reached := make(chan struct{})
	e.wf.Artifacts = slowUpload{e.wf.Artifacts, reached}
	uploaded := make(chan error, 1)
	err := e.wf.Tx.InTx(t.Context(), func(ctx context.Context) error {
		up, cancel := context.WithTimeout(context.WithValue(t.Context(), uploading{}, true), 10*time.Second)
		go func() {
			defer cancel()
			_, err := e.wf.StoreProjectFile(up, workflowapp.ProjectFile{ProjectID: "p1", Name: "u.md", Data: []byte("# U"),
				Attempt: workflowapp.ArtifactAttempt{Runner: "other", Step: "upload", Fence: 1}, Current: func(context.Context) error { return nil }})
			uploaded <- err
		}()
		<-reached
		_, err := e.ex.CompleteAttemptWithReport(ctx, e.runner, a.Step, a.Fence, e.clk.Now(), &protocol.AgentReport{Result: "# Done"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-uploaded; err != nil {
		t.Fatalf("the upload waited for the report and the report for it: %v", err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportDone {
		t.Fatalf("report %+v", v)
	}
}

// KIN-701: a report that ran past the queue's timeout and has to run again is given to the next runner, not failed. One
// that no runner ever really started is not passed around for good.
func TestRequeuedReportWaitsAnew(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	r := e.ask(t)
	e.clk.Add(40 * time.Minute)
	a := e.start(t, r.ID)
	e.clk.Add(25 * time.Minute)
	if _, err := e.wf.StopAgent(t.Context(), "claude"); err != nil {
		t.Fatal(err)
	}
	again := e.start(t, r.ID)
	if again.Fence != a.Fence+1 || e.view(t, r.ID).State != workflow.ReportRunning {
		t.Fatalf("second run %+v", again)
	}
	e.clk.Add(workflow.DefaultChatQueueTimeout)
	if err := e.ex.HoldAttemptForNetwork(t.Context(), e.runner, again.Step, again.Fence, "x", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.Error != workflow.ReportErrNotTaken {
		t.Fatalf("no sandbox for an hour: %+v", v)
	}
}

// KIN-701: how a report fails, and what stays of it.
func TestReportFailures(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end   func(t *testing.T, e reportEnv, a protocol.Assign) error
		want  workflow.ReportError
		files int
	}{
		"its time": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			return e.ex.FailAttemptWithCode(t.Context(), e.runner, a.Step, a.Fence, protocol.FailureTimeout, "x", e.clk.Now())
		}, workflow.ReportErrTimeout, 1},
		"its tokens": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			if err := e.ex.RecordAgentReport(t.Context(), e.runner, a.Step, a.Fence, protocol.AgentReport{Usage: &protocol.AgentUsage{InputTokens: 7}}); err != nil {
				return err
			}
			return e.ex.FailAttemptWithCode(t.Context(), e.runner, a.Step, a.Fence, protocol.FailureBudget, "x", e.clk.Now())
		}, workflow.ReportErrBudget, 1},
		"a silent runner": {func(t *testing.T, e reportEnv, _ protocol.Assign) error {
			e.clk.Add(workflow.DefaultReportTimeout + workflow.ChatAnswerGrace)
			return e.wf.Schedule(t.Context())
		}, workflow.ReportErrTimeout, 1},
		"a runner that lost it": {func(t *testing.T, e reportEnv, _ protocol.Assign) error {
			e.clk.Add(workflow.ChatLostAfter)
			return e.wf.ReconcileRunner(t.Context(), e.runner, nil)
		}, workflow.ReportErrRunnerLost, 1},
		"a full storage": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			e.wf.ArtifactLimits.Quota = 1
			return e.complete(t, a, "x")
		}, workflow.ReportErrStorage, 0},
		"a refusal halfway": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, "second.md", "# Two", false); err != nil {
				return err
			}
			e.wf.ArtifactLimits.MaxFiles = 1
			return e.complete(t, a, "x")
		}, workflow.ReportErrStorage, 1},
		"a save refused for want of room": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			quota := e.wf.ArtifactLimits.Quota
			e.wf.ArtifactLimits.Quota = 8
			var full *workflow.ArtifactError
			if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, "more.md", "too much", false); !errors.As(err, &full) {
				t.Fatalf("over the quota: %v", err)
			}
			if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, "part.md", "# P", false); err != nil {
				t.Fatal(err)
			}
			e.wf.ArtifactLimits.Quota = quota
			return e.complete(t, a, "Saved.")
		}, workflow.ReportErrStorage, 1},
		"a disk that cannot be written": {func(t *testing.T, e reportEnv, a protocol.Assign) error {
			e.wf.ArtifactFiles = brokenFiles{e.wf.ArtifactFiles}
			if err := e.complete(t, a, "x"); err == nil {
				t.Fatal("the runner must send its result again")
			}
			if v, err := e.wf.Reports.Report(t.Context(), strings.TrimPrefix(a.Step, "report_")); err != nil || v.State != workflow.ReportRunning {
				t.Fatalf("before the deadline %+v %v", v, err)
			}
			e.clk.Add(workflow.DefaultReportTimeout + workflow.ChatAnswerGrace)
			return e.wf.Schedule(t.Context())
		}, workflow.ReportErrStorage, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newReportEnv(t, t.TempDir())
			r := e.ask(t)
			a := e.start(t, r.ID)
			if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, "part.md", "# Part", false); err != nil {
				t.Fatal(err)
			}
			if err := c.end(t, e, a); err != nil {
				t.Fatal(err)
			}
			if v := e.view(t, r.ID); v.State != workflow.ReportFailed || v.Error != c.want || v.Reason == "" || len(v.Files) != c.files {
				t.Fatalf("report %+v", v)
			}
			if d := e.audited(t, workflowapp.KindReportFailed); d["error"] != string(c.want) || d["files"] != strconv.Itoa(c.files) {
				t.Fatalf("audit %v", d)
			}
		})
	}
	t.Run("no answer", func(t *testing.T) {
		t.Parallel()
		e := newReportEnv(t, t.TempDir())
		r := e.ask(t)
		if err := e.complete(t, e.start(t, r.ID), " "); err != nil {
			t.Fatal(err)
		}
		if v := e.view(t, r.ID); v.Error != workflow.ReportErrEmpty {
			t.Fatalf("report %+v", v)
		}
	})
}

// KIN-701: a CLI at its limit, a disabled runner and a stopped CLI put the report back into the queue.
func TestReportGoesBackToTheQueue(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(ctx context.Context, e reportEnv, a protocol.Assign) error{
		"limit": func(ctx context.Context, e reportEnv, a protocol.Assign) error {
			return e.ex.HoldAttemptForCLILimit(ctx, e.runner, a.Step, a.Fence, "rate_limit", "x", time.Time{}, e.clk.Now())
		},
		"disabled": func(ctx context.Context, e reportEnv, _ protocol.Assign) error {
			return e.wf.ReleaseRunner(ctx, e.runner, workflowapp.ReleaseDisabled)
		},
		"agent stopped": func(ctx context.Context, e reportEnv, _ protocol.Assign) error {
			n, err := e.wf.StopAgent(ctx, "claude")
			if err == nil && n != 1 {
				err = errors.New("the report was not stopped")
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newReportEnv(t, t.TempDir())
			r := e.ask(t)
			a := e.start(t, r.ID)
			if err := end(t.Context(), e, a); err != nil {
				t.Fatal(err)
			}
			if v := e.view(t, r.ID); v.State != workflow.ReportQueued || v.RunnerID != "" {
				t.Fatalf("report %+v", v)
			}
			if err := e.complete(t, a, "late"); !errors.Is(err, runners.ErrStaleAttempt) {
				t.Fatalf("late: %v", err)
			}
		})
	}
}

// KIN-701: who may ask, the same request twice, how many at once, and why one waits.
func TestReportRightsKeysAndWaiting(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	ctx := t.Context()
	ask := func(p auth.Principal, project, key string) (workflow.Report, bool, error) {
		return e.wf.CreateReport(ctx, p, workflowapp.NewReport{ProjectID: project, Title: "T", Brief: "B", RequestKey: key})
	}
	if _, _, err := ask(auth.Principal{UserID: "stranger"}, "p1", ""); !errors.Is(err, workflow.ErrNotFound) {
		t.Fatalf("a stranger: %v", err)
	}
	const key = "7f0c1f0e-4d0a-4d3e-9b1e-0a4f0f1f2a3b"
	first, replayed, err := ask(ownerP, "p1", key)
	if err != nil || replayed {
		t.Fatal(replayed, err)
	}
	if again, replayed, err := ask(ownerP, "p1", key); err != nil || !replayed || again.ID != first.ID {
		t.Fatalf("again %+v %v %v", again, replayed, err)
	}
	if _, err := e.wf.Report(ctx, auth.Principal{UserID: "stranger"}, first.ID); !errors.Is(err, workflow.ErrNotFound) {
		t.Fatalf("a stranger reads: %v", err)
	}
	if _, err := e.wf.StopReport(ctx, auth.Principal{UserID: "stranger"}, first.ID); !errors.Is(err, workflow.ErrNotFound) {
		t.Fatalf("a stranger stops: %v", err)
	}
	for range workflow.MaxActiveReports - 1 {
		e.ask(t)
	}
	var limit *workflow.LimitError
	if _, _, err := ask(ownerP, "p1", ""); !errors.As(err, &limit) || limit.Code != workflow.LimitActiveReports {
		t.Fatalf("one too many: %v", err)
	}

	e.wf.Agents = plannerRouter{agent: "codex"}
	if err := e.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, first.ID); v.State != workflow.ReportQueued || v.Wait != workflow.ReportWaitNoReader {
		t.Fatalf("with Codex alone %+v", v)
	}
	e.wf.Agents = plannerRouter{agent: "claude"}
	e.wf.Runners = e.pool // online, but none runs chat turns
	if v := e.view(t, first.ID); v.Wait != workflow.ReportWait(workflow.ChatWaitNoRunner) {
		t.Fatalf("without a chat runner %+v", v)
	}
	e.clk.Add(workflow.DefaultChatQueueTimeout)
	if err := e.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, first.ID); v.Error != workflow.ReportErrNotTaken || !strings.Contains(v.Reason, "no online runner") {
		t.Fatalf("expired %+v", v)
	}
}

type busyPool struct{ chatPool }

func (p busyPool) Candidates(ctx context.Context, projectID string) ([]workflowapp.Candidate, error) {
	cs, err := p.chatPool.Candidates(ctx, projectID)
	for i := range cs {
		cs[i].MaxParallel = 1
	}
	return cs, err
}

// KIN-701 AC5: a running report takes a slot of its runner.
func TestReportTakesARunnerSlot(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	e.wf.Runners = busyPool{chatPool{e.pool}}
	first := e.ask(t)
	e.clk.Add(time.Second)
	second := e.ask(t)
	a := e.start(t, first.ID)
	if v := e.view(t, second.ID); v.State != workflow.ReportQueued || v.Wait != workflow.ReportWait(workflow.ChatWaitBusy) {
		t.Fatalf("second %+v", v)
	}
	if err := e.complete(t, a, "# Done"); err != nil {
		t.Fatal(err)
	}
	e.start(t, second.ID)
}

// KIN-701 AC3: the run's CLI is given one tool with a token of its own; what it saves is cleaned, limited and masked,
// also when a secret comes in two parts, and the token opens nothing else.
func TestSaveDocumentTool(t *testing.T) {
	t.Parallel()
	e := newReportEnv(t, t.TempDir())
	ctx, logger := t.Context(), slog.New(slog.DiscardHandler)
	reachable := true
	reaches := func(context.Context, string, string, string, *url.URL) (bool, error) { return reachable, nil }
	wireReportTools(e.files.Signer, e.channel, runnerCommands(e.inst), reaches, e.wf.ReportOfAttempt, "https://panel.example", logger)
	// Maintenance mode refuses people's changes, not what a run that goes on hands over.
	ops := &operations.Service{Paused: func() bool { return true }, Audit: mcpAudit{newAudit(e.inst, logger).Service}, Extensions: []operations.Extension{saveDocumentTool(e.wf)},
		Panel: &panel.Panel{Workflow: e.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(e.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Version: "test", Logger: logger, Authenticate: reportToolSubject(e.files.Signer, e.wf,
		orchestratorActors{shareAccounts{identitydb.NewUserRepository(e.inst.DB)}})}, time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	r := e.ask(t)
	e.start(t, r.ID)
	sent := func() protocol.Assign {
		cmds, err := runnersdb.New(e.inst.DB).CommandsAfter(ctx, e.runner, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		q := cmds[len(cmds)-1]
		if strings.Contains(string(q.Body), reportTokenPrefix) {
			t.Fatal("the token is in the command log")
		}
		b, err := e.channel.Prepare(ctx, e.runner, q)
		if err != nil {
			t.Fatal(err)
		}
		var a protocol.Assign
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	reachable = false
	if a := sent(); a.Tools != nil || strings.Contains(a.Prompt, saveDocument) {
		t.Fatalf("a run that does not reach the panel: %+v", a.Tools)
	}
	reachable = true
	a := sent()
	if a.Tools == nil || len(a.Tools.Names) != 1 || a.Tools.Names[0] != saveDocument || a.Tools.URL != "https://panel.example/mcp" ||
		len(a.Tools.Token) > 512 || !strings.Contains(a.Prompt, saveDocument) {
		t.Fatalf("tools %+v", a.Tools)
	}
	c := &mcpClient{t: t, base: srv.URL, token: a.Tools.Token}
	c.initialize()
	if got := c.tools(); len(got) != 1 || got[0] != saveDocument {
		t.Fatalf("offered %v", got)
	}
	save := func(name, content string, add bool) string {
		_, refused := c.call(saveDocument, map[string]any{"projectId": "p1", "name": name, "content": content, "append": add})
		return refused
	}
	secret := "AKIAIOSFODNN7EXAMPLE"
	for _, s := range []struct {
		name, content string
		add, refused  bool
	}{
		{"../../docs/logic.md", "# Logic\n" + secret + "\nid AKIAIOSF", false, false},
		{"logic.md", "ODNN7EXAMPLE end\n", true, false},
		{"run.sh", "#!/bin/sh", false, true},
		{"x.md", "%PDF-1.7", false, true},
		{"x.md", strings.Repeat("x", workflow.MaxDocumentChunk+1), false, true},
	} {
		if msg := save(s.name, s.content, s.add); (msg != "") != s.refused {
			t.Errorf("%s: %q", s.name, msg)
		}
	}
	if _, msg := c.call(saveDocument, map[string]any{"projectId": "p2", "name": "x.md", "content": "x"}); msg == "" {
		t.Error("saved into another project")
	}
	if msg := save("logic.md", "", true); msg == "" {
		t.Error("an empty part was saved")
	}
	if msg := save("logic.md", "last\n", true); msg != "" { // makes up for the refusals before
		t.Error(msg)
	}
	for what, tok := range map[string]string{
		"another fence":   reportTokenPrefix + e.files.Signer.SignReport(e.runner, a.Step, a.Fence+1),
		"another runner":  reportTokenPrefix + e.files.Signer.SignReport("r-other", a.Step, a.Fence),
		"an upload token": reportTokenPrefix + e.files.Signer.SignOutputs(e.runner, a.Step, a.Fence),
		"a forged one":    a.Tools.Token + "x",
	} {
		if code, _, _ := (&mcpClient{t: t, base: srv.URL, token: tok}).post(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil); code != 401 {
			t.Errorf("%s = %d", what, code)
		}
	}
	for what, s := range map[string]operations.Subject{"a person": {Principal: ownerP, CanAct: true, AllProjects: true},
		"another run": {Principal: ownerP, CanAct: true, AllProjects: true, Only: func(n string) bool { return n != saveDocument }}} {
		for _, o := range ops.Operations(s) {
			if o.Name == saveDocument {
				t.Errorf("%s is offered the tool", what)
			}
		}
	}
	if err := e.complete(t, a, "Saved."); err != nil {
		t.Fatal(err)
	}
	v := e.view(t, r.ID)
	if len(v.Files) != 1 || v.Files[0].Name != "logic.md" {
		t.Fatalf("files %+v", v.Files)
	}
	if got := e.file(t, v.Files[0].ID); strings.Contains(got, secret) || !strings.HasPrefix(got, "# Logic\n") || !strings.HasSuffix(got, " end\nlast\n") {
		t.Fatalf("file %q", got)
	}
	if code, _, _ := c.post(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil); code != 401 {
		t.Fatalf("the token after the end = %d", code)
	}
}

const fakeReportClaude = `#!/bin/sh
cat > /dev/null
printf '%s\n' "$@" > "ARGS"
s='"session_id":"2e09f582-b226-4d32-b186-82390622e9ce","parent_tool_use_id":null'
printf '%s\n' '{"type":"system","subtype":"init","model":"opus","claude_code_version":"2.1.347",'"$s}"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"# Business logic\n\nOrders are paid first.","num_turns":1,"usage":{"input_tokens":3,"output_tokens":2},'"$s}"
`

// KIN-701 AC1, AC2: end to end with a real runner and a fake CLI. The CLI is started with the arguments of a chat turn
// (only the reading tools) in a checkout of the repository, and its answer can be downloaded as Markdown.
func TestReportEndToEnd(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	logs := &syncBuf{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	bin, pool := t.TempDir(), &onePool{}
	argsFile := filepath.Join(bin, "args")
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(strings.Replace(fakeReportClaude, "ARGS", argsFile, 1)), 0o700); err != nil { //nolint:gosec // executable fake CLI
		t.Fatal(err)
	}
	g, err := gitcli.New("file://"+scopeOrigin(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ws := testWorkspaces{&workspaceapp.Manager{Git: g, Scanner: scan.Scanner{}, Store: fsstore.Store{DataDir: dir}}}
	cp := startCPTuned(t, newDataDir(t), "127.0.0.1:0", fakeSources{"p1 acme/app": {Branch: "dev"}}, &e2eClock{}, logger,
		func(inst *bootstrap.Installation, wf *workflowapp.Service, _ *runnersgw.Handler, ch *runnersapp.Channel) {
			wf.Runners, wf.Agents = chatPool{pool}, plannerRouter{agent: "claude"}
			repo := workflowdb.New(inst.DB)
			wf.Planning, wf.Discussion, wf.Chats, wf.Reports = repo, repo, repo, repo
			files, err := wireAttachments(wf, inst, workflow.DefaultAttachmentLimits(), ch, logger)
			if err != nil {
				t.Fatal(err)
			}
			wireArtifacts(wf, inst, artifactConfig{Limits: workflow.DefaultArtifactLimits()}, ch, files, nil)
		})
	id, key := cp.seed(t, "p1")
	startRunnerTuned(t, dir, cp.addr, id, key, nil, nil, ws, 0, func(x *sessionapp.Executor, ch *connapp.Channel) []connapp.LinkHandler {
		x.Logger, ch.Logger = logger, logger
		dialect, err := cliagent.DialectFor("claude")
		if err != nil {
			t.Fatal(err)
		}
		x.Agents = &cliagent.Agents{Poll: 5 * time.Millisecond, Adapters: map[string]*cliagent.Adapter{"claude": {
			Dialect: dialect, Config: cliagent.Config{Binary: filepath.Join(bin, "claude"), Home: t.TempDir()}}}}
		return nil
	})
	pool.mu.Lock()
	pool.ids = []string{id}
	pool.mu.Unlock()
	ctx := t.Context()
	r, _, err := cp.wf.CreateReport(ctx, ownerP, workflowapp.NewReport{ProjectID: "p1", Title: "Business logic", Brief: "All of it."})
	if err != nil {
		t.Fatal(err)
	}
	var v workflowapp.ReportView
	waitFor(t, "the report", func() (bool, string) {
		_ = cp.wf.Schedule(ctx) // refused until the runner told what it can do
		if v, err = cp.wf.Report(ctx, ownerP, r.ID); err != nil {
			t.Fatal(err)
		}
		return !v.State.Active(), string(v.State) + "\n" + logs.String()
	})
	if v.State != workflow.ReportDone || len(v.Files) != 1 || v.Usage.InputTokens != 3 {
		t.Fatalf("report %+v", v)
	}
	if got := (reportEnv{controlPlane: cp}).file(t, v.Files[0].ID); got != "# Business logic\n\nOrders are paid first.\n" {
		t.Fatalf("file %q", got)
	}
	argv, err := os.ReadFile(argsFile) //nolint:gosec // written by the fake CLI
	if err != nil {
		t.Fatal(err)
	}
	if got := string(argv); !strings.Contains(got, "--tools\nRead,Glob,Grep\n") || !strings.Contains(got, "--permission-mode\ndefault\n") ||
		strings.Contains(got, "dangerously") {
		t.Fatalf("argv %q", got)
	}
}
