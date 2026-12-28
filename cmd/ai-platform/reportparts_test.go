package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newPartsEnv is newReportEnv with a second repository, acme/web, in the project.
func newPartsEnv(t *testing.T) reportEnv {
	t.Helper()
	e := newReportEnv(t, t.TempDir())
	if _, err := e.inst.DB.ExecContext(t.Context(), `INSERT INTO project_repositories(id, project_id, owner, name, integration_branch, created_at, updated_at)
		VALUES ('r3', 'p1', 'acme', 'web', 'dev', '2026-11-26T00:00:00Z', '2026-11-26T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e reportEnv) save(t *testing.T, a protocol.Assign, name, content string) {
	t.Helper()
	if _, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, name, content, false); err != nil {
		t.Fatal(err)
	}
}

// archive returns the report's two files: the archive by path, and the table of contents.
func (e reportEnv) archive(t *testing.T, v workflowapp.ReportView) (map[string]string, string) {
	t.Helper()
	if len(v.Files) != 2 {
		t.Fatalf("files %+v", v.Files)
	}
	packed := slices.IndexFunc(v.Files, func(f workflow.Artifact) bool { return f.Kind == workflow.ArtifactArchive })
	if packed < 0 || v.Files[packed].Name != "Business logic.zip" || v.Files[1-packed].Name != "Business logic.md" ||
		v.Files[1-packed].Kind != workflow.ArtifactMarkdown {
		t.Fatalf("files %+v", v.Files)
	}
	raw := e.file(t, v.Files[packed].ID)
	z, err := zip.NewReader(bytes.NewReader([]byte(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out, e.file(t, v.Files[1-packed].ID)
}

// KIN-707 AC1, AC3: a project with two repositories is read by two runs, one after another, each with its share of the
// report's limits; both parts and a common table of contents are the result.
func TestReportCoversEveryRepository(t *testing.T) {
	t.Parallel()
	e := newPartsEnv(t)
	r := e.ask(t)
	a := e.start(t, r.ID)
	if a.Repository != "acme/app" || a.MaxTokens != workflow.DefaultReportTokens/2 || a.TimeoutSec != int64(workflow.DefaultReportTimeout/2/time.Second) {
		t.Fatalf("first run %+v", a)
	}
	e.save(t, a, "logic.md", "# App\n")
	e.clk.Add(10 * time.Minute)
	if err := e.complete(t, a, "Saved."); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportQueued || len(v.Files) != 0 || v.Parts[0].State != workflow.ReportPartDone {
		t.Fatalf("between the runs %+v", v)
	}
	if err := e.complete(t, a, "again"); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("the first run ended: %v", err)
	}
	b := e.start(t, r.ID)
	if b.Repository != "acme/web" || b.Fence != a.Fence+1 || b.MaxTokens != workflow.DefaultReportTokens-15 || b.TimeoutSec != 20*60 {
		t.Fatalf("second run gets what the first one left: %+v", b)
	}
	if err := e.complete(t, b, "# Web"); err != nil {
		t.Fatal(err)
	}
	v := e.view(t, r.ID)
	if v.State != workflow.ReportDone || v.Usage.InputTokens != 20 {
		t.Fatalf("done %+v", v)
	}
	files, index := e.archive(t, v)
	if len(files) != 3 || files["acme/app/logic.md"] != "# App\n" || files["acme/web/report.md"] != "# Web\n" ||
		!strings.Contains(files["index.md"], "(acme/app/logic.md)") || !strings.Contains(files["index.md"], "(acme/web/report.md)") {
		t.Fatalf("archive %v", files)
	}
	if !strings.Contains(index, "acme/app/logic.md") || !strings.Contains(index, "acme/web/report.md") {
		t.Fatalf("index %s", index)
	}
	if d := e.audited(t, workflowapp.KindReportFinished); d["repositories"] != "2" || d["repositoriesFailed"] != "0" || d["files"] != "2" || d["workMs"] != "600000" {
		t.Fatalf("audit %v", d)
	}
}

// KIN-707 AC2: a part that fails, first or last, does not take the other along, and is named with its reason.
func TestReportNamesARepositoryItCouldNotRead(t *testing.T) {
	t.Parallel()
	noAccess := func(t *testing.T, e reportEnv, a protocol.Assign) {
		if err := e.ex.FailAttemptWithCode(t.Context(), e.runner, a.Step, a.Fence, "", "workspace: repository not found", e.clk.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		broken string
		fail   func(t *testing.T, e reportEnv, a protocol.Assign)
		want   workflow.ReportError
		named  string
	}{
		"no access, first": {"acme/app", noAccess, workflow.ReportErrCheckout, "no access to the repository (`workspace: repository not found`)"},
		"no access, last":  {"acme/web", noAccess, workflow.ReportErrCheckout, "no access to the repository (`workspace: repository not found`)"},
		"an empty directory": {"acme/web", func(t *testing.T, e reportEnv, a protocol.Assign) {
			e.send(t, a, 1, protocol.EventStarted, protocol.Started{Agent: "claude"}) // no workspace.prepared before it
			cmds, err := runnersdb.New(e.inst.DB).CommandsAfter(t.Context(), e.runner, 0, 100)
			if err != nil || cmds[len(cmds)-1].Kind != protocol.CommandCancel {
				t.Fatalf("the run is stopped: %v %v", cmds, err)
			}
		}, workflow.ReportErrCheckout, "got no checkout of the repository"},
		"a silent runner": {"acme/app", func(t *testing.T, e reportEnv, _ protocol.Assign) {
			e.clk.Add(workflow.DefaultReportTimeout/2 + workflow.ChatAnswerGrace)
			if err := e.wf.Schedule(t.Context()); err != nil {
				t.Fatal(err)
			}
		}, workflow.ReportErrTimeout, "the time ran out"},
		"changed files": {"acme/app", func(t *testing.T, e reportEnv, a protocol.Assign) {
			e.save(t, a, "bad.md", "x")
			if err := e.wf.ReportChangedFiles(t.Context(), a.Step, e.runner, a.Fence, []string{"x"}); err != nil {
				t.Fatal(err)
			}
		}, workflow.ReportErrChangedFiles, "it may only read"},
		"left the project": {"acme/web", nil, workflow.ReportErrRepository, "not in the project any more"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPartsEnv(t)
			r := e.ask(t)
			for _, repo := range []string{"acme/app", "acme/web"} {
				if repo == c.broken && c.fail == nil {
					if _, err := e.inst.DB.ExecContext(t.Context(), "DELETE FROM project_repositories WHERE id = 'r3'"); err != nil {
						t.Fatal(err)
					}
					if err := e.wf.Schedule(t.Context()); err != nil {
						t.Fatal(err)
					}
					continue
				}
				a := e.start(t, r.ID)
				if a.Repository != repo {
					t.Fatalf("assigned %+v", a)
				}
				if repo == c.broken {
					c.fail(t, e, a)
				} else if err := e.complete(t, a, "# Ready"); err != nil {
					t.Fatal(err)
				}
			}
			v := e.view(t, r.ID)
			i := slices.IndexFunc(v.Parts, func(p workflow.ReportPart) bool { return p.Repository == c.broken })
			if v.State != workflow.ReportDone || v.Parts[i].Error != c.want || v.Parts[1-i].State != workflow.ReportPartDone {
				t.Fatalf("report %+v", v)
			}
			files, index := e.archive(t, v)
			if len(files) != 2 || files[v.Parts[1-i].Repository+"/report.md"] != "# Ready\n" {
				t.Fatalf("archive %v", files)
			}
			for _, text := range []string{index, files["index.md"]} {
				if _, after, ok := strings.Cut(text, "## "+c.broken); !ok || !strings.Contains(after, c.named) {
					t.Fatalf("not named:\n%s", text)
				}
			}
			if d := e.audited(t, workflowapp.KindReportFinished); d["repositoriesFailed"] != "1" {
				t.Fatalf("audit %v", d)
			}
		})
	}
	t.Run("none could be read", func(t *testing.T) {
		t.Parallel()
		e := newPartsEnv(t)
		r := e.ask(t)
		noAccess(t, e, e.start(t, r.ID))
		noAccess(t, e, e.start(t, r.ID))
		if v := e.view(t, r.ID); v.State != workflow.ReportFailed || v.Error != workflow.ReportErrCheckout || len(v.Files) != 0 ||
			!strings.Contains(v.Reason, "acme/app: ") || !strings.Contains(v.Reason, "acme/web: ") {
			t.Fatalf("report %+v", v)
		}
	})
}

// KIN-707 AC3: the limits are the report's: what one part spent is not there for the next, and what is ready stays.
func TestReportPartsStayWithinItsLimits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		took  time.Duration
		spent int64
		want  workflow.ReportError
	}{
		"time":   {workflow.DefaultReportTimeout, 1, workflow.ReportErrTimeout},
		"tokens": {time.Minute, workflow.DefaultReportTokens, workflow.ReportErrBudget},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPartsEnv(t)
			r := e.ask(t)
			a := e.start(t, r.ID)
			e.clk.Add(c.took)
			if _, err := e.ex.CompleteAttemptWithReport(t.Context(), e.runner, a.Step, a.Fence, e.clk.Now(), &protocol.AgentReport{Result: "# Ready",
				Usage: &protocol.AgentUsage{InputTokens: c.spent}}); err != nil {
				t.Fatal(err)
			}
			if err := e.wf.Schedule(t.Context()); err != nil {
				t.Fatal(err)
			}
			if last := lastAssign(t, e.controlPlane, e.runner); last.Fence != a.Fence {
				t.Fatalf("a run past the limit %+v", last)
			}
			v := e.view(t, r.ID)
			if v.State != workflow.ReportDone || v.Parts[1].Error != c.want {
				t.Fatalf("report %+v", v)
			}
			if files, _ := e.archive(t, v); files["acme/app/report.md"] != "# Ready\n" {
				t.Fatalf("archive %v", files)
			}
		})
	}
	t.Run("an interrupted run", func(t *testing.T) {
		t.Parallel()
		e := newReportEnv(t, t.TempDir())
		r := e.ask(t)
		a := e.start(t, r.ID)
		e.save(t, a, "half.md", "# Half")
		e.clk.Add(workflow.DefaultReportTimeout)
		if _, err := e.wf.StopAgent(t.Context(), "claude"); err != nil {
			t.Fatal(err)
		}
		if err := e.wf.Schedule(t.Context()); err != nil {
			t.Fatal(err)
		}
		if v := e.view(t, r.ID); v.State != workflow.ReportFailed || v.Error != workflow.ReportErrTimeout || len(v.Files) != 1 || v.Files[0].Name != "half.md" {
			t.Fatalf("report %+v", v)
		}
	})
	t.Run("no runner for the rest", func(t *testing.T) {
		t.Parallel()
		e := newPartsEnv(t)
		r := e.ask(t)
		if err := e.complete(t, e.start(t, r.ID), "# Ready"); err != nil {
			t.Fatal(err)
		}
		e.wf.Runners = e.pool // online, but none runs chat turns
		e.clk.Add(workflow.DefaultChatQueueTimeout)
		if err := e.wf.Schedule(t.Context()); err != nil {
			t.Fatal(err)
		}
		v := e.view(t, r.ID)
		if files, _ := e.archive(t, v); v.State != workflow.ReportDone || v.Parts[1].Error != workflow.ReportErrNotTaken || len(files) != 2 {
			t.Fatalf("report %+v %v", v, files)
		}
	})
}

// KIN-707 AC3: a stop, during a run or between two, ends the whole chain; a retry writes every part again.
func TestStopEndsEveryPartOfAReport(t *testing.T) {
	t.Parallel()
	for name, between := range map[string]bool{"during a run": false, "between two": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPartsEnv(t)
			r := e.ask(t)
			a := e.start(t, r.ID)
			if between {
				if err := e.complete(t, a, "# Ready"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.wf.StopReport(t.Context(), ownerP, r.ID); err != nil {
				t.Fatal(err)
			}
			if err := e.wf.Schedule(t.Context()); err != nil {
				t.Fatal(err)
			}
			if runs := chatAssigns(t, e.controlPlane, e.runner); len(runs) != 1 {
				t.Fatalf("the chain went on: %+v", runs)
			}
			if v := e.view(t, r.ID); v.State != workflow.ReportStopped || len(v.Files) != 0 {
				t.Fatalf("stopped %+v", v)
			}
			if _, err := e.wf.RetryReport(t.Context(), ownerP, r.ID); err != nil {
				t.Fatal(err)
			}
			if again := e.start(t, r.ID); again.Repository != "acme/app" || again.Fence != a.Fence+1 {
				t.Fatalf("retried %+v", again)
			}
		})
	}
}

// KIN-707: a report that ran during the upgrade (migration 0128 gives it one nameless part) ends as it was started.
func TestReportFromBeforeThePartsEnds(t *testing.T) {
	t.Parallel()
	e := newPartsEnv(t)
	r := e.ask(t)
	a := e.start(t, r.ID)
	if _, err := e.inst.DB.ExecContext(t.Context(), "UPDATE project_reports SET parts_json = '[{}]'"); err != nil {
		t.Fatal(err)
	}
	e.save(t, a, "logic.md", "# Logic\n")
	if err := e.complete(t, a, "Saved."); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportDone || len(v.Files) != 1 || v.Files[0].Name != "logic.md" {
		t.Fatalf("report %+v", v)
	}
}

// send delivers the attempt's n-th event through the runner channel, as the runner does; every attempt has its own spool.
func (e reportEnv) send(t *testing.T, a protocol.Assign, n int64, kind string, body any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	p, err := json.Marshal(protocol.Event{Epoch: "e" + strconv.FormatInt(a.Fence, 10), Seq: n, Step: a.Step, Fence: a.Fence, AttemptSeq: n,
		Kind: kind, At: e.clk.Now().UnixMilli(), Body: b})
	if err != nil {
		t.Fatal(err)
	}
	acked := false
	s := runnersapp.Session{ID: "s1", RunnerID: e.runner, Send: func(context.Context, string, any) error { acked = true; return nil }}
	if err := e.channel.Handle(t.Context(), s, protocol.Envelope{Type: protocol.TypeEvent, Payload: p}); err != nil || !acked {
		t.Fatalf("%s: acked %v, %v", kind, acked, err)
	}
}

// KIN-707: with the check as `serve` wires it, a run that reported its checkout goes on, part after part, to the end.
func TestReportRunsWithACheckoutGoOn(t *testing.T) {
	t.Parallel()
	e := newPartsEnv(t)
	if e.wf.ReportCheckout == nil {
		t.Fatal("the channel does not check the checkout of a report")
	}
	r := e.ask(t)
	for i, repo := range []string{"acme/app", "acme/web"} {
		a := e.start(t, r.ID)
		e.send(t, a, 1, protocol.EventWorkspacePrepared, protocol.WorkspacePrepared{Repository: repo, Base: "dev"})
		e.send(t, a, 2, protocol.EventStarted, protocol.Started{Agent: "claude"})
		if v := e.view(t, r.ID); a.Repository != repo || v.State != workflow.ReportRunning || v.Fence != a.Fence || v.Parts[i].State != workflow.ReportPartPending {
			t.Fatalf("part %d after its start %+v", i, v)
		}
		e.send(t, a, 3, protocol.EventCompleted, protocol.Completed{Agent: &protocol.AgentReport{Result: "# " + repo}})
	}
	v := e.view(t, r.ID)
	if files, _ := e.archive(t, v); v.State != workflow.ReportDone || files["acme/app/report.md"] != "# acme/app\n" || files["acme/web/report.md"] != "# acme/web\n" {
		t.Fatalf("report %+v %v", v, files)
	}
}

// KIN-707: a run of the second part that is interrupted is repeated for that part alone; one that is lost fails it. The
// first part stays either way.
func TestReportPartInterruptedInTheMiddle(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end    func(ctx context.Context, e reportEnv, a protocol.Assign) error
		repeat bool
	}{
		"the CLI's limit": {func(ctx context.Context, e reportEnv, a protocol.Assign) error {
			return e.ex.HoldAttemptForCLILimit(ctx, e.runner, a.Step, a.Fence, "rate_limit", "x", time.Time{}, e.clk.Now())
		}, true},
		"no network sandbox": {func(ctx context.Context, e reportEnv, a protocol.Assign) error {
			return e.ex.HoldAttemptForNetwork(ctx, e.runner, a.Step, a.Fence, "x", e.clk.Now())
		}, true},
		"a lost run": {func(ctx context.Context, e reportEnv, _ protocol.Assign) error {
			e.clk.Add(workflow.ChatLostAfter)
			return e.wf.ReconcileRunner(ctx, e.runner, nil)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPartsEnv(t)
			r := e.ask(t)
			first := e.start(t, r.ID)
			e.save(t, first, "logic.md", "# App")
			if err := e.complete(t, first, "Saved."); err != nil {
				t.Fatal(err)
			}
			b := e.start(t, r.ID)
			e.save(t, b, "logic.md", "# Half")
			if err := c.end(t.Context(), e, b); err != nil {
				t.Fatal(err)
			}
			want := "# Half"
			if c.repeat {
				if v := e.view(t, r.ID); v.State != workflow.ReportQueued || v.Parts[0].State != workflow.ReportPartDone || v.Parts[1].State != workflow.ReportPartPending {
					t.Fatalf("interrupted %+v", v)
				}
				again := e.start(t, r.ID)
				if again.Repository != "acme/web" || again.Fence != b.Fence+1 {
					t.Fatalf("repeated %+v", again)
				}
				if err := e.complete(t, b, "late"); !errors.Is(err, runners.ErrStaleAttempt) {
					t.Fatalf("the interrupted run: %v", err)
				}
				want = "# Web"
				e.save(t, again, "new.md", want)
				if err := e.complete(t, again, "Saved."); err != nil {
					t.Fatal(err)
				}
			}
			v := e.view(t, r.ID)
			files, _ := e.archive(t, v)
			name, failed := "acme/web/new.md", workflow.ReportError("")
			if !c.repeat {
				name, failed = "acme/web/logic.md", workflow.ReportErrRunnerLost
			}
			if v.State != workflow.ReportDone || v.Parts[1].Error != failed || len(files) != 3 || files["acme/app/logic.md"] != "# App" || files[name] != want {
				t.Fatalf("report %+v %v", v, files)
			}
		})
	}
}

// KIN-707: a report that ran during the upgrade and is interrupted runs again on the project's main repository, without
// what its first run had saved; when no time is left for that, the saved documents are its files.
func TestInterruptedReportFromBeforeThePartsRunsAgain(t *testing.T) {
	t.Parallel()
	for name, ran := range map[string]time.Duration{"again": time.Minute, "no time left": workflow.DefaultReportTimeout} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newPartsEnv(t)
			r := e.ask(t)
			a := e.start(t, r.ID)
			if _, err := e.inst.DB.ExecContext(t.Context(), "UPDATE project_reports SET parts_json = '[{}]'"); err != nil {
				t.Fatal(err)
			}
			e.save(t, a, "logic.md", "# Old")
			e.clk.Add(ran)
			if err := e.ex.HoldAttemptForCLILimit(t.Context(), e.runner, a.Step, a.Fence, "rate_limit", "x", time.Time{}, e.clk.Now()); err != nil {
				t.Fatal(err)
			}
			if ran == workflow.DefaultReportTimeout {
				if err := e.wf.Schedule(t.Context()); err != nil {
					t.Fatal(err)
				}
				if v := e.view(t, r.ID); v.Error != workflow.ReportErrTimeout || len(v.Files) != 1 || e.file(t, v.Files[0].ID) != "# Old" {
					t.Fatalf("report %+v", v)
				}
				return
			}
			b := e.start(t, r.ID)
			if b.Repository != "acme/app" || b.Fence != a.Fence+1 {
				t.Fatalf("second run %+v", b)
			}
			e.save(t, b, "new.md", "# New")
			if err := e.complete(t, b, "Saved."); err != nil {
				t.Fatal(err)
			}
			if v := e.view(t, r.ID); v.State != workflow.ReportDone || len(v.Files) != 1 || v.Files[0].Name != "new.md" {
				t.Fatalf("report %+v", v)
			}
		})
	}
}

// KIN-707: a part that saves all it may leaves the next one its share of the documents' size.
func TestReportPartsShareTheRoomForDocuments(t *testing.T) {
	t.Parallel()
	e := newPartsEnv(t)
	r := e.ask(t)
	a := e.start(t, r.ID)
	chunk, saved := strings.Repeat("x", workflow.MaxDocumentChunk), 0
	var full *workflow.DocumentError
	for i := 0; full == nil; i++ {
		name := strconv.Itoa(i*workflow.MaxDocumentChunk/workflow.MaxDocumentBytes) + ".md"
		_, err := e.wf.SaveReportDocument(t.Context(), a.Step, e.runner, a.Fence, name, chunk, true)
		if err != nil && !errors.As(err, &full) {
			t.Fatal(err)
		}
		if err == nil {
			saved += len(chunk)
		}
	}
	if full.Code != workflow.DocumentsTooLarge || saved != workflow.MaxReportBytes/2 {
		t.Fatalf("the first part saved %d bytes: %v", saved, full)
	}
	if err := e.complete(t, a, "x"); err != nil {
		t.Fatal(err)
	}
	b := e.start(t, r.ID)
	e.save(t, b, "web.md", "# Web")
	if err := e.complete(t, b, "Saved."); err != nil {
		t.Fatal(err)
	}
	if v := e.view(t, r.ID); v.State != workflow.ReportDone || v.Parts[0].Error != workflow.ReportErrStorage || v.Parts[1].State != workflow.ReportPartDone {
		t.Fatalf("report %+v", v)
	}
}

// KIN-707, KIN-704: a report on several repositories that was asked for in the chat tells it once, when the whole chain has
// ended, with its files and with the repositories that failed, however the last part ended.
func TestChatIsToldOfAReportWithAFailedPart(t *testing.T) {
	t.Parallel()
	for name, last := range map[string]func(t *testing.T, e reportEnv, a protocol.Assign){
		"by the runner": func(t *testing.T, e reportEnv, a protocol.Assign) {
			if err := e.ex.FailAttemptWithCode(t.Context(), e.runner, a.Step, a.Fence, "", "workspace: repository not found", e.clk.Now()); err != nil {
				t.Fatal(err)
			}
		},
		"by the scheduler": func(t *testing.T, e reportEnv, _ protocol.Assign) {
			e.clk.Add(workflow.DefaultReportTimeout + workflow.ChatAnswerGrace)
			if err := e.wf.Schedule(t.Context()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newReportChat(t, newPartsEnv(t))
			c.say(t, projectChat, askReport, reportAnswer)
			id := c.one(t, projectChat, "report_started").Report.ID
			if err := c.complete(t, c.start(t, id), "# App"); err != nil {
				t.Fatal(err)
			}
			b := c.start(t, id)
			if n := len(c.about(t, projectChat, "report_done")) + len(c.about(t, projectChat, "report_failed")) + len(c.about(t, projectChat, "report_started")); n != 1 {
				t.Fatalf("%d messages about a report that goes on", n)
			}
			last(t, c.reportEnv, b)
			m := c.one(t, projectChat, "report_done")
			if len(m.Files) != 2 || !strings.Contains(m.Text, "Not covered in full: acme/web: ") || strings.Contains(m.Text, "acme/app: ") ||
				!strings.HasPrefix(m.Params.Untrusted.Detail, "acme/web: ") {
				t.Fatalf("%q %+v %+v", m.Text, m.Params.Untrusted, m.Files)
			}
		})
	}
}
