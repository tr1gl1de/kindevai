package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// readingWorkspaces copies every repository but acme/gone.
type readingWorkspaces struct {
	fakeWorkspaces
	own  string
	refs []domain.ReadRef
}

func (w *readingWorkspaces) PrepareReads(_ context.Context, _ string, _ int64, own string, rs []domain.ReadRef) domain.Reads {
	w.own, w.refs = own, rs
	out := domain.Reads{Dir: "/data/reads/S1-1"}
	for _, r := range rs {
		x := domain.ReadRepository{Repository: r.Repository, Branch: r.Base, SHA: "abc", Dir: out.Dir + "/" + r.Repository, LeftOut: 2}
		if r.Repository == "acme/gone" {
			x = domain.ReadRepository{Repository: r.Repository, Missing: protocol.ReadMissingFetch}
		}
		out.Repositories = append(out.Repositories, x)
	}
	return out
}

func readingAssign(t *testing.T, adapter string) protocol.Command {
	t.Helper()
	a := cliAssignment(adapter)
	b, err := json.Marshal(protocol.Assign{Step: a.Step, Fence: a.Fence, Execution: a.Execution, Task: a.Task, Project: a.Project,
		Repository: a.Repository, Adapter: a.Adapter, Prompt: a.Prompt, Base: "dev", Reads: []protocol.RepositoryRead{
			{Repository: "acme/lib", Base: "dev", Credential: &protocol.GitCredential{Token: "ghs_readToken123"}}, {Repository: "acme/gone", Base: "dev"}}})
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Command{ID: "assign/S1/1", Seq: 1, Kind: protocol.CommandAssign, Body: b}
}

// KIN-329: the CLI gets the copies as directories it may read, is told what is missing, and runs although one is. The report
// names what it got; the token reaches the workspace context only.
func TestCLIAttemptGetsOtherRepositoriesToRead(t *testing.T) {
	t.Parallel()
	x, l, j, ev, ag := newCLIExecutor()
	ws := &readingWorkspaces{}
	x.Workspaces = ws
	if err := x.Command(t.Context(), readingAssign(t, domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "launched", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.launched) == 1 })
	ag.mu.Lock()
	req, prompt := ag.prepared[0], ag.prompts[0]
	ag.mu.Unlock()
	if len(req.ReadDirs) != 1 || req.ReadDirs[0] != "/data/reads/S1-1" || len(req.AddDirs) != 0 {
		t.Fatalf("request %+v", req)
	}
	if !strings.Contains(prompt, "/data/reads/S1-1/acme/lib") || !strings.Contains(prompt, "- acme/gone: it could not be fetched") {
		t.Fatalf("prompt %q", prompt)
	}
	if len(ws.refs) != 2 || ws.refs[0].Token.Reveal() != "ghs_readToken123" || ws.own != cliAssignment("").Repository {
		t.Fatalf("asked for %+v besides %s", ws.refs, ws.own)
	}
	prep := ev.ofKind(protocol.EventWorkspacePrepared)
	if len(prep) != 1 || !strings.Contains(prep[0].body, `"reads":[{"repository":"acme/lib","branch":"dev","sha":"abc","leftOut":2},{"repository":"acme/gone","missing":"fetch_failed"}]`) {
		t.Fatalf("report %+v", prep)
	}
	recs, _ := j.List()
	if b, _ := json.Marshal(recs); strings.Contains(string(b), "ghs_readToken123") || strings.Contains(prompt, "ghs_") {
		t.Fatal("the token is in the journal or the prompt")
	}
	// A token a git error or the CLI would print is masked like the attempt's own.
	_, _ = l.launched[0].Stdout.Write([]byte("leak ghs_readToken123 end\n"))
	l.proc(0).end(domain.Exit{})
	waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
	for _, e := range ev.evs {
		if strings.Contains(e.body, "ghs_readToken123") {
			t.Fatalf("%s shows the token", e.kind)
		}
	}
}

// KIN-329: a runner whose workspaces cannot copy runs the attempt and says so; only an AI CLI ever gets other repositories.
func TestReadsNeverFailAnAttemptAndAreForCLIsOnly(t *testing.T) {
	t.Parallel()
	x, l, _, _, ag := newCLIExecutor()
	x.Workspaces = &fakeWorkspaces{}
	if err := x.Command(t.Context(), readingAssign(t, domain.AgentCodex)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "launched", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return len(l.launched) == 1 })
	ag.mu.Lock()
	if len(ag.prepared[0].ReadDirs) != 0 || !strings.Contains(ag.prompts[0], "- acme/lib: it could not be copied") {
		t.Errorf("%+v %q", ag.prepared[0], ag.prompts[0])
	}
	ag.mu.Unlock()
	x.KillAll()
	mock, push := assignment("P1"), assignment("P1")
	push.Adapter, push.Role, push.Base, push.DiffHead, push.Scenario = domain.AdapterPublish, domain.RolePublisher, "dev", strings.Repeat("a", 40), ""
	for _, a := range []domain.Assignment{mock, push} {
		if err := domain.CheckAssignment(a, domain.Policy{}); err != nil {
			t.Fatal(err)
		}
		a.Reads = []domain.ReadRef{{Repository: "acme/lib"}}
		if domain.CheckAssignment(a, domain.Policy{}) == nil {
			t.Errorf("%s may read other repositories", a.Adapter)
		}
	}
}
