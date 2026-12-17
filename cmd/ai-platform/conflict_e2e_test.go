package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/nettest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/scan"
	workspaceapp "github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Conflict resolution end to end (KIN-389): a Control Plane wired like `serve` (workflow, approvals, runner gateway and
// channel, outbox, GitHub App adapter), a runner of the real packages with real git worktrees and a fake `claude`
// CLI, and a fake GitHub whose repository is a real bare git repository: it answers like GitHub does (mergeable null
// first, then false with mergeable_state "dirty"; 405 "Pull Request is not mergeable"; 409 when the head moved) and
// merges for real.

// conflictCLI is the fake AI CLI: it reviews (approves), implements the line its task names, and resolves a merge
// conflict by keeping both rules. FAIL-RESOLUTION leaves the conflict; OUTSIDE-SCOPE also writes outside the scope.
const conflictCLI = `#!/bin/sh
p=$(cat)
s='"session_id":"2e09f582-b226-4d32-b186-82390622e9ce"'
say() {
  printf '{"type":"system","subtype":"init","model":"opus","claude_code_version":"2.1.347",%s}\n' "$s"
  printf '{"type":"result","subtype":"success","is_error":false,"result":%s,"num_turns":1,"usage":{"input_tokens":1,"output_tokens":1},%s}\n' "$1" "$s"
}
case "$p" in
*"## Work to review"*)
  say '"{\"verdict\":\"approve\",\"summary\":\"both rules kept\",\"findings\":[]}"'; exit 0;;
*"conflict resolution round"*)
  case "$p" in *FAIL-RESOLUTION*) say '"{\"summary\":\"I could not decide\"}"'; exit 0;; esac
  case "$p" in *OUTSIDE-SCOPE*) echo x > outside.txt;; esac
  printf 'package api\n\nvar Rules = []string{"from dev", "from the task"}\n' > api/login.go
  say '"{\"summary\":\"Kept both login rules: the one dev added and the one this task adds.\"}"'; exit 0;;
esac
printf 'package api\n\nvar Rules = []string{"from the task"}\n' > api/login.go
say '"{\"summary\":\"did it\"}"'
`

// gitIn runs the system git in dir with a fixed identity; it returns the trimmed output and whether it succeeded.
func gitIn(t *testing.T, dir string, args ...string) (string, bool) {
	t.Helper()
	cmd := exec.CommandContext(context.WithoutCancel(t.Context()), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=dev",
		"GIT_AUTHOR_EMAIL=dev@example.com", "GIT_COMMITTER_NAME=dev", "GIT_COMMITTER_EMAIL=dev@example.com")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, ok := gitIn(t, dir, args...)
	if !ok {
		t.Fatalf("git %v: %s", args, out)
	}
	return out
}

// conflictGitHub is GitHub's REST API of acme/app over the bare repository origin.
type conflictGitHub struct {
	t      *testing.T
	origin string
	mu     sync.Mutex
	prs    map[int]*fakePR
	next   int
	// computed is, per pull request, the head and base GitHub last worked mergeability out for: a pull request whose
	// head or base moved since answers mergeable null ("unknown") once, like GitHub computing it lazily.
	computed map[int]string
	answers  []string // "<number> <mergeable_state>" of every read
	merges   []string // "<number> <code>"
	// ciRunning holds every check run in progress until the test releases it (the merge waits for CI meanwhile).
	ciRunning bool
}

func (f *conflictGitHub) setCI(running bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ciRunning = running
}

type fakePR struct {
	number      int
	head, base  string
	state       string
	merged      bool
	mergeCommit string
}

func newConflictGitHub(t *testing.T, origin string) *conflictGitHub {
	return &conflictGitHub{t: t, origin: origin, prs: map[int]*fakePR{}, next: 50, computed: map[int]string{}, ciRunning: true}
}

func (f *conflictGitHub) sha(ref string) string {
	out, _ := gitIn(f.t, f.origin, "rev-parse", "--verify", "--quiet", "refs/heads/"+ref)
	return out
}

// conflicts asks git whether head merges into base without a conflict (git merge-tree, like GitHub's test merge).
func (f *conflictGitHub) conflicts(pr *fakePR) bool {
	_, ok := gitIn(f.t, f.origin, "merge-tree", "--write-tree", "refs/heads/"+pr.base, "refs/heads/"+pr.head)
	return !ok
}

func (f *conflictGitHub) view(pr *fakePR) map[string]any {
	v := map[string]any{"number": pr.number, "html_url": "https://github.com/acme/app/pull/" + strconv.Itoa(pr.number),
		"state": pr.state, "merged": pr.merged, "body": "", "head": map[string]any{"ref": pr.head, "sha": f.sha(pr.head)},
		"base": map[string]any{"ref": pr.base, "sha": f.sha(pr.base)}}
	if pr.merged {
		v["merge_commit_sha"] = pr.mergeCommit
	}
	return v
}

func (f *conflictGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	route := r.Method + " " + r.URL.Path
	const repo = "/repos/acme/app"
	switch {
	case route == "GET /app":
		reply(200, map[string]any{"slug": "kindevai"})
	case route == "GET "+repo+"/installation":
		reply(200, map[string]any{"id": 77})
	case route == "POST /app/installations/77/access_tokens":
		reply(201, map[string]any{"token": "ghs_conflict", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	case route == "GET "+repo:
		reply(200, map[string]any{"default_branch": "dev"})
	case strings.HasPrefix(route, "GET "+repo+"/branches/"):
		reply(200, map[string]any{"protected": true})
	case strings.HasPrefix(route, "GET "+repo+"/rules/branches/"):
		reply(200, []any{map[string]any{"type": "pull_request"}})
	case strings.HasPrefix(route, "GET "+repo+"/commits/") && strings.HasSuffix(route, "/check-runs") && f.ciRunning &&
		route != "GET "+repo+"/commits/dev/check-runs":
		reply(200, map[string]any{"total_count": 1, "check_runs": []any{map[string]any{"name": "ci", "status": "in_progress"}}})
	case strings.HasPrefix(route, "GET "+repo+"/commits/") && strings.HasSuffix(route, "/check-runs"):
		reply(200, map[string]any{"total_count": 1, "check_runs": []any{map[string]any{"name": "ci", "status": "completed",
			"conclusion": "success"}}})
	case route == "GET "+repo+"/pulls":
		head := strings.TrimPrefix(r.URL.Query().Get("head"), "acme:")
		out := []any{}
		for _, pr := range f.prs {
			if pr.state == "open" && pr.head == head {
				out = append(out, f.view(pr))
			}
		}
		reply(200, out)
	case route == "POST "+repo+"/pulls":
		var in struct{ Head, Base string }
		_ = json.Unmarshal(body, &in)
		f.next++
		pr := &fakePR{number: f.next, head: in.Head, base: in.Base, state: "open"}
		f.prs[pr.number] = pr
		reply(201, f.view(pr))
	case strings.HasPrefix(route, "PATCH "+repo+"/pulls/"):
		reply(200, map[string]any{})
	case strings.HasPrefix(route, "GET "+repo+"/pulls/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, repo+"/pulls/"))
		pr := f.prs[n]
		if pr == nil {
			reply(404, map[string]any{"message": "Not Found"})
			return
		}
		v := f.view(pr)
		key := f.sha(pr.head) + " " + f.sha(pr.base)
		switch {
		case pr.merged:
			v["mergeable"], v["mergeable_state"] = nil, "unknown"
		case f.computed[n] != key:
			f.computed[n] = key // GitHub starts computing it now; this answer does not know yet
			v["mergeable"], v["mergeable_state"] = nil, "unknown"
		case f.conflicts(pr):
			v["mergeable"], v["mergeable_state"] = false, "dirty"
		default:
			v["mergeable"], v["mergeable_state"] = true, "clean"
		}
		f.answers = append(f.answers, strconv.Itoa(n)+" "+v["mergeable_state"].(string))
		reply(200, v)
	case strings.HasPrefix(route, "PUT "+repo+"/pulls/") && strings.HasSuffix(route, "/merge"):
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, repo+"/pulls/"), "/merge"))
		pr := f.prs[n]
		var in struct {
			SHA string `json:"sha"`
		}
		_ = json.Unmarshal(body, &in)
		switch {
		case pr == nil || pr.merged:
			reply(405, map[string]any{"message": "Pull Request is not mergeable"})
		case in.SHA != f.sha(pr.head):
			f.merges = append(f.merges, strconv.Itoa(n)+" 409")
			reply(409, map[string]any{"message": "Head branch was modified. Review and try the merge again."})
		case f.conflicts(pr):
			f.merges = append(f.merges, strconv.Itoa(n)+" 405")
			reply(405, map[string]any{"message": "Pull Request is not mergeable"})
		default:
			sha := f.mergeForReal(pr)
			f.merges = append(f.merges, strconv.Itoa(n)+" 200")
			pr.merged, pr.state, pr.mergeCommit = true, "closed", sha
			reply(200, map[string]any{"sha": sha, "merged": true, "message": "Pull Request successfully merged"})
		}
	default:
		reply(404, map[string]any{"message": "Not Found"})
	}
}

// mergeForReal merges the pull request's head into its base in the origin with a merge commit.
func (f *conflictGitHub) mergeForReal(pr *fakePR) string {
	clone := f.t.TempDir()
	mustGit(f.t, clone, "clone", "-q", "-b", pr.base, f.origin, ".")
	mustGit(f.t, clone, "fetch", "-q", "origin", pr.head)
	mustGit(f.t, clone, "merge", "-q", "--no-ff", "-m", "Merge pull request #"+strconv.Itoa(pr.number), "FETCH_HEAD")
	mustGit(f.t, clone, "push", "-q", "origin", pr.base)
	return mustGit(f.t, clone, "rev-parse", "HEAD")
}

func (f *conflictGitHub) snapshot() (answers, merges []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.answers...), append([]string(nil), f.merges...)
}

// mergePool is the project's runner, which merges for a conflict resolution (it advertised CapabilityMerge).
type mergePool struct{ id string }

func (p mergePool) Candidates(context.Context, string) ([]workflowapp.Candidate, error) {
	return []workflowapp.Candidate{{ID: p.id, Tools: []string{"git", "claude"}, DiskHeavyAllowed: true, Merges: true}}, nil
}

// claudeRouter routes every role to the fake claude.
type claudeRouter struct{}

func (claudeRouter) Route(context.Context, string, string, string) (workflowapp.AgentRoute, error) {
	return workflowapp.AgentRoute{Chain: []workflow.AgentChoice{{Agent: "claude"}}}, nil
}

// mergeWorkspaces adapts the workspace Manager to the session ports as the ai-runner binary does (with the merge).
type mergeWorkspaces struct{ m *workspaceapp.Manager }

func (w mergeWorkspaces) Prepare(ctx context.Context, r sessionapp.WorkspaceRequest) (string, protocol.WorkspacePrepared, error) {
	p, err := w.m.Prepare(ctx, workspaceapp.Request{Step: r.Step, Fence: r.Fence, Task: r.Task, Repository: r.Repository,
		Base: r.Base, Token: workspaceapp.NewToken(r.Token.Reveal()), ReadOnly: r.ReadOnly, BranchHead: r.BranchHead,
		Merge: r.Merge, Progress: r.Progress})
	out := protocol.WorkspacePrepared{Repository: p.Repository, Branch: p.Branch, Base: p.Base, BaseSHA: p.BaseSHA}
	if p.Merge != nil {
		out.Merge = &protocol.MergeReport{Into: p.Merge.Into, Total: p.Merge.Total}
		for _, c := range p.Merge.Conflicts {
			out.Merge.Conflicts = append(out.Merge.Conflicts, protocol.ConflictFile{Path: c.Path, Lines: c.Lines, Binary: c.Binary})
		}
	}
	return p.Dir, out, err
}

func (w mergeWorkspaces) Finish(ctx context.Context, step string, fence int64) (*protocol.WorkspaceChanges, error) {
	res, err := w.m.Finish(ctx, step, fence)
	ch, err := testChanges(res, err)
	if ch != nil && res.Merge != nil {
		ch.Merge = &protocol.MergeOutcome{Into: res.Merge.Into, Unresolved: res.Merge.Unresolved}
	}
	return ch, err
}

func (w mergeWorkspaces) Changes(ctx context.Context, step string, fence int64) (*protocol.WorkspaceChanges, error) {
	ch, err := testChanges(w.m.Changes(ctx, step, fence))
	if ch != nil {
		ch.Interim = true
	}
	return ch, err
}

func (w mergeWorkspaces) Diff(ctx context.Context, step string, fence int64, from, to string, limit int) (string, bool, error) {
	return w.m.Diff(ctx, step, fence, from, to, limit)
}

func (w mergeWorkspaces) MergeContext(ctx context.Context, step string, fence int64, limit int) (string, error) {
	return w.m.MergeContext(ctx, step, fence, limit)
}

func (w mergeWorkspaces) Push(ctx context.Context, r sessionapp.PushRequest) (protocol.WorkspacePushed, error) {
	branch, err := w.m.Push(ctx, workspaceapp.PushRequest{Step: r.Step, Task: r.Task, Repository: r.Repository, Head: r.Head,
		Token: workspaceapp.NewToken(r.Token.Reveal()), Base: r.Base})
	return protocol.WorkspacePushed{Repository: r.Repository, Branch: branch, HeadSHA: r.Head}, err
}

// conflictEnv is the whole installation of one scenario.
type conflictE2E struct {
	cp     *controlPlane
	gh     *conflictGitHub
	origin string
}

func newConflictE2E(t *testing.T) *conflictE2E {
	t.Helper()
	e2eSlot(t)
	root, src := t.TempDir(), t.TempDir()
	mustGit(t, src, "init", "-q", "-b", "dev")
	if err := os.MkdirAll(filepath.Join(src, "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "api", "login.go"), []byte("package api\n\nvar Rules = []string{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, src, "add", "-A")
	mustGit(t, src, "commit", "-q", "-m", "init")
	origin := filepath.Join(root, "acme", "app.git")
	mustGit(t, root, "clone", "-q", "--bare", src, origin)
	gh := newConflictGitHub(t, origin)
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)

	logger := slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	inst := bootstrapWhenUnlocked(t, ctx, newDataDir(t))
	audit := newAudit(inst, logger)
	msg := newMessaging(inst, logger)
	hub := runnersapp.NewHub()
	tel := newTelemetry(inst, msg, logger)
	integ := newIntegrations(inst, msg, audit, srv.URL, logger)
	apv := newApprovals(inst, msg, audit, integ, logger)
	apv.Workflow.LeaseTTL = e2eLeaseTTL
	gateway := newRunnerGateway(inst, hub, tel, nil, nil, logger)
	channel := newRunnerChannel(inst, apv.Workflow, runners.DefaultRetention(), logger)
	channel.PollInterval = 20 * time.Millisecond
	attachRunnerChannel(gateway, channel)
	wireExecution(apv.Workflow, channel, gateway, tel, hub, logger)
	attachCheckoutSource(channel, integ.GitHub, runnerReads(inst))
	attachScopeCheck(channel, apv.Approvals, apv.Workflow)
	wirePublishing(apv.Workflow, inst, msg, integ.GitHub)
	wireCI(apv.Workflow, apv.Gate, msg, integ.GitHub)
	apv.Workflow.Planning, apv.Workflow.Discussion = workflowdb.New(inst.DB), workflowdb.New(inst.DB)
	apv.Workflow.Agents = claudeRouter{}
	mux := http.NewServeMux()
	gateway.Register(mux)
	ln, err := nettest.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	server.RegisterOnShutdown(hub.Shutdown)
	go func() { _ = server.Serve(ln) }()
	cp := &controlPlane{addr: ln.Addr().String(), inst: inst, wf: apv.Workflow, approvals: apv.Approvals, hub: hub, tel: tel,
		clock: &e2eClock{}}
	id, key := cp.seed(t, "p1")
	apv.Workflow.Runners = mergePool{id: id}
	if _, err := inst.DB.ExecContext(ctx, `UPDATE project_repositories SET test_command = '! grep -q "<<<<<<<" api/login.go'
		WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := integ.GitHub.ConfigureGitHub(ctx, ownerP, integrationsapp.GitHubInput{AppID: "42", PrivateKey: rsaKeyPEM(t),
		WebhookSecret: acceptHookToken}); err != nil {
		t.Fatal(err)
	}
	stopMsg := msg.start(ctx)
	stopScheduler := startScheduler(ctx, apv.Workflow, e2eSchedule, logger)
	stopRecon := startCIReconciler(ctx, apv.Workflow, 200*time.Millisecond, logger)
	t.Cleanup(func() {
		stopRecon()
		stopScheduler()
		stopMsg()
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		_ = server.Shutdown(sctx)
		_ = gateway.Wait(sctx)
		cancel()
		_ = inst.Close()
	})

	bin, runDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(conflictCLI), 0o700); err != nil { //nolint:gosec // executable fake CLI
		t.Fatal(err)
	}
	g, err := gitcli.New("file://"+root, nil)
	if err != nil {
		t.Fatal(err)
	}
	ws := mergeWorkspaces{&workspaceapp.Manager{Git: g, Scanner: scan.Scanner{}, Store: fsstore.Store{DataDir: runDir}}}
	startRunnerTuned(t, runDir, cp.addr, id, key, nil, nil, ws, 0, func(x *sessionapp.Executor, _ *connapp.Channel) []connapp.LinkHandler {
		dialect, err := cliagent.DialectFor("claude")
		if err != nil {
			t.Fatal(err)
		}
		x.Agents = &cliagent.Agents{Poll: 5 * time.Millisecond, Adapters: map[string]*cliagent.Adapter{"claude": {
			Dialect: dialect, Config: cliagent.Config{Binary: filepath.Join(bin, "claude"), Home: t.TempDir()}}}}
		return nil
	})
	// KIN-508: the risk policy merges L1 only where the Owner switched Merge on.
	if _, err := cp.approvals.SetAutonomy(t.Context(), ownerP, "p1", approvalsapp.AutonomyInput{Project: approvals.Autonomy{Merge: true},
		Acknowledged: []approvals.Exposure{approvals.ExposureExternalTracker, approvals.ExposureUnknownVisibility,
			approvals.ExposurePublicRepository}}); err != nil {
		t.Fatal(err)
	}
	return &conflictE2E{cp: cp, gh: gh, origin: origin}
}

// start creates a task whose plan (L1: merged by the policy) changes api/login.go and starts it.
func (e *conflictE2E) start(t *testing.T, title string) string {
	t.Helper()
	ctx := t.Context()
	task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: title})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.cp.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: workflow.RiskL1, MaxParallel: 1, Summary: title, Tests: []string{"login rules"},
		Steps: []workflow.PlanStep{{Key: "api", Title: "Change the login rules", Repository: "acme/app", Scope: []string{"api/**"}}}}
	if _, err := e.cp.wf.SubmitPlan(ctx, task.ID, plan, "owner1"); err != nil {
		t.Fatal(err)
	}
	return task.ID
}

// prOpened waits until the task's pull request is open and VERIFYING (CI green is told by check runs on request).
func (e *conflictE2E) prOpened(t *testing.T, taskID string) workflow.GitArtifact {
	t.Helper()
	var a workflow.GitArtifact
	e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool {
		arts, _ := e.cp.wf.TaskChangeSet(t.Context(), taskID)
		if len(arts) == 1 && arts[0].State == workflow.ArtifactOpen {
			a = arts[0]
		}
		return a.PRNumber > 0
	})
	return a
}

// devChanged commits another rule to dev, as another task's merge would.
func (e *conflictE2E) devChanged(t *testing.T) string {
	t.Helper()
	clone := t.TempDir()
	mustGit(t, clone, "clone", "-q", "-b", "dev", e.origin, ".")
	if err := os.WriteFile(filepath.Join(clone, "api", "login.go"), []byte("package api\n\nvar Rules = []string{\"from dev\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, clone, "commit", "-q", "-am", "KIN-2: a rule from another task")
	mustGit(t, clone, "push", "-q", "origin", "dev")
	return mustGit(t, clone, "rev-parse", "HEAD")
}

// moved tells the Control Plane that dev moved, as GitHub's push webhook does.
func (e *conflictE2E) moved(t *testing.T, head string) {
	t.Helper()
	if err := e.cp.wf.IntegrationMoved(t.Context(), "acme/app", "dev", head, "push-"+head); err != nil {
		t.Fatal(err)
	}
}

func (e *conflictE2E) file(t *testing.T, ref, path string) string {
	t.Helper()
	return mustGit(t, e.origin, "show", ref+":"+path)
}

// Acceptance (KIN-389): while a task's pull request waits, another task's change to the same file reaches dev; GitHub
// first says it does not know (mergeable null), then that the pull request conflicts. The agent merges dev into the
// task's branch on the runner (a merge commit, no force push), resolves it, the project's tests and the review pass, the
// push is a fast-forward, and the normal merge gate merges it. The conversation says what happened in plain words.
func TestConflictE2EResolvedAndMerged(t *testing.T) {
	t.Parallel()
	e := newConflictE2E(t)
	taskID := e.start(t, "Add the task's login rule")
	before := e.prOpened(t, taskID)
	// dev moves before the merge: the policy merge would race it, so the gate's own 405 path is the other test's.
	head := e.devChanged(t)
	e.moved(t, head)
	e.gh.setCI(false)
	d := e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskCompleted })
	arts, _ := e.cp.wf.TaskChangeSet(t.Context(), taskID)
	a := arts[0]
	if got := e.file(t, "dev", "api/login.go"); !strings.Contains(got, `"from dev", "from the task"`) {
		t.Fatalf("dev after the merge:\n%s", got)
	}
	parents := strings.Fields(mustGit(t, e.origin, "log", "-1", "--format=%P", a.HeadSHA))
	if len(parents) != 2 || parents[0] != before.HeadSHA || parents[1] != head {
		t.Fatalf("the resolution %s has parents %v, want %s (the published head) and %s (dev)", a.HeadSHA, parents, before.HeadSHA, head)
	}
	answers, merges := e.gh.snapshot()
	if !containsPrefix(answers, strconv.Itoa(before.PRNumber)+" unknown") || !containsPrefix(answers, strconv.Itoa(before.PRNumber)+" dirty") {
		t.Fatalf("GitHub's answers %v", answers)
	}
	if len(merges) == 0 || merges[len(merges)-1] != strconv.Itoa(before.PRNumber)+" 200" {
		t.Fatalf("merges %v", merges)
	}
	if d.Execution == nil || d.Execution.Steps[0].ConflictRound != 1 {
		t.Fatalf("execution %+v", d.Execution)
	}
	thread, err := e.cp.wf.PlanDiscussion(t.Context(), ownerP, taskID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range thread.Messages {
		if m.Notice == workflow.NoticeConflictResolved {
			found = m.Details["files"] == "api/login.go" && strings.Contains(m.Details["summary"], "Kept both login rules") &&
				m.Details["tests"] == workflow.TestsPassed && !strings.Contains(m.Text, "<<<<<<<")
		}
	}
	if !found {
		t.Fatalf("no plain summary in the conversation: %+v", thread.Messages)
	}
}

// Acceptance (KIN-389): nobody told the Control Plane that dev moved: the conflict is found when GitHub refuses the merge
// (405); GitHub then still computes (null) and the gate asks again later, finds the conflict and the agent resolves it.
func TestConflictE2EFoundAtTheMerge(t *testing.T) {
	t.Parallel()
	e := newConflictE2E(t)
	taskID := e.start(t, "Add the task's login rule")
	e.prOpened(t, taskID)
	e.devChanged(t) // no push webhook arrives
	e.gh.setCI(false)
	e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskCompleted })
	_, merges := e.gh.snapshot()
	if len(merges) < 2 || !strings.HasSuffix(merges[0], " 405") || !strings.HasSuffix(merges[len(merges)-1], " 200") {
		t.Fatalf("merges %v", merges)
	}
	if got := e.file(t, "dev", "api/login.go"); !strings.Contains(got, `"from dev", "from the task"`) {
		t.Fatalf("dev:\n%s", got)
	}
}

// Acceptance (KIN-389): a resolution that changes a file outside the step's approved scope is held by the scope check
// and asks the Owner; nothing is pushed or merged meanwhile.
func TestConflictE2EOutsideTheScopeAsksTheOwner(t *testing.T) {
	t.Parallel()
	e := newConflictE2E(t)
	taskID := e.start(t, "Add the task's login rule OUTSIDE-SCOPE")
	before := e.prOpened(t, taskID)
	e.moved(t, e.devChanged(t))
	e.cp.waitTask(t, taskID, heldForApproval)
	req := e.cp.scopeRequest(t, taskID)
	if len(req.Paths) != 1 || req.Paths[0] != "outside.txt" {
		t.Fatalf("approval %+v", req)
	}
	if got := e.gh.sha(before.Branch); got != before.HeadSHA {
		t.Fatalf("the branch moved to %s while the Owner is asked", got)
	}
}

// Acceptance (KIN-389): an agent that cannot resolve the conflict is retried within the attempt budget, then stops and
// asks a person in plain words with both options; the pull request and its branch stay as they were.
func TestConflictE2EFailedResolutionAsksAPerson(t *testing.T) {
	t.Parallel()
	e := newConflictE2E(t)
	taskID := e.start(t, "Add the task's login rule FAIL-RESOLUTION")
	before := e.prOpened(t, taskID)
	e.moved(t, e.devChanged(t))
	d := e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool {
		return d.Task.State == workflow.TaskBlocked && d.Task.BlockReason == workflow.WaitCI
	})
	if !strings.Contains(d.Task.Reason.Detail, "Retry merge") || strings.Contains(d.Task.Reason.Detail, "<<<<<<<") {
		t.Fatalf("the question: %q", d.Task.Reason.Detail)
	}
	st := d.Execution.Steps[0]
	attempts := 0
	for _, a := range st.Attempts {
		if a.Role == workflow.StepRoleImplementer && a.State == workflow.AttemptFailed {
			attempts++
		}
	}
	if st.ConflictStop != workflow.ConflictStopFailed || attempts != workflow.DefaultMaxAttempts {
		t.Fatalf("stop %q after %d failed resolutions", st.ConflictStop, attempts)
	}
	if got := e.gh.sha(before.Branch); got != before.HeadSHA {
		t.Fatalf("the branch moved to %s", got)
	}
	items, err := e.cp.approvals.List(t.Context(), ownerP, approvalsapp.ListQuery{TaskID: taskID,
		States: []approvals.State{approvals.StatePending}})
	if err != nil || len(items) != 0 {
		t.Fatalf("pending approvals %+v %v", items, err)
	}
}

// Acceptance (KIN-389, KIN-37): someone else pushed to the task's branch: GitHub answers the merge with 409; nothing is
// merged and the task asks the Owner (no conflict resolution on a branch the platform did not publish).
func TestConflictE2EHeadMovedIsNeverMerged(t *testing.T) {
	t.Parallel()
	e := newConflictE2E(t)
	taskID := e.start(t, "Add the task's login rule")
	before := e.prOpened(t, taskID)
	clone := t.TempDir()
	mustGit(t, clone, "clone", "-q", "-b", before.Branch, e.origin, ".")
	if err := os.WriteFile(filepath.Join(clone, "api", "extra.go"), []byte("package api\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustGit(t, clone, "add", "-A")
	mustGit(t, clone, "commit", "-q", "-m", "someone else")
	mustGit(t, clone, "push", "-q", "origin", before.Branch)
	e.gh.setCI(false) // CI of the published head turns green; the pull request's head is someone else's now
	d := e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskBlocked })
	_, merges := e.gh.snapshot()
	for _, m := range merges {
		if strings.HasSuffix(m, " 200") {
			t.Fatalf("merged: %v", merges)
		}
	}
	if d.Execution.Steps[0].ConflictRound != 0 || !strings.Contains(d.Task.Reason.Detail, "moved") {
		t.Fatalf("round %d, reason %q", d.Execution.Steps[0].ConflictRound, d.Task.Reason.Detail)
	}
}

func containsPrefix(list []string, p string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
