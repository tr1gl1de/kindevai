package app

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// fakeOutputs records the returns and the watchdog's measurements.
type fakeOutputs struct {
	mu       sync.Mutex
	returns  []string // dir|token
	over     string
	measured []string
	block    chan struct{} // Return waits for it (or ctx) when set
	tracker  []byte        // the collected tracker actions file (KIN-478)
	trackerW string        // why it could not be read
	read     []string      // the directories it was read from
	lost     string        // Return ends with this Lost
	decision []byte        // the collected decision request (KIN-480)
	decideW  string        // why it could not be read
	decided  []string      // the directories it was read from
}

func (f *fakeOutputs) DecisionRequest(dir string) ([]byte, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decided = append(f.decided, dir)
	return f.decision, f.decideW
}

func (f *fakeOutputs) TrackerActions(dir string) ([]byte, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read = append(f.read, dir)
	return f.tracker, f.trackerW
}

func (f *fakeOutputs) OutputLimits() domain.OutputLimits { return domain.DefaultOutputLimits() }

func (f *fakeOutputs) Over(outbox string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.measured = append(f.measured, outbox)
	return f.over
}

func (f *fakeOutputs) Return(ctx context.Context, dir, token string, res domain.OutputsResult,
	save func(domain.OutputsResult)) domain.OutputsResult {
	f.mu.Lock()
	f.returns = append(f.returns, dir+"|"+token)
	block := f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return res
		}
	}
	res.Returned = append(res.Returned, domain.ReturnedOutput{ID: "a1", Name: "report.md", Size: 6, SHA256: strings.Repeat("a", 64)})
	res.Skip("passwd", domain.SkipSymlink)
	res.Handled, res.Done, res.Lost = 1, true, f.lost
	save(res)
	return res
}

func (f *fakeOutputs) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.returns...)
}

// AC (KIN-132): a CLI attempt with an upload token gets its outbox (outside the worktree, named in the prompt); after
// the CLI ended its collected files are returned with the token before the end is reported, which carries their
// manifest; the token is masked in the output.
func TestCLIAttemptReturnsItsOutputs(t *testing.T) {
	t.Parallel()
	x, l, j, ev, ag := newCLIExecutor()
	out := &fakeOutputs{}
	x.Outputs = out
	a := cliAssignment(domain.AgentClaude)
	a.OutputsToken = domain.NewSecret("upload-token")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	req := ag.prepared[0]
	if req.Outputs != "/work/S1-1/"+domain.OutputsDir || !strings.Contains(ag.prompts[0], "$"+domain.OutputsEnv) ||
		!strings.Contains(ag.prompts[0], req.Outputs) {
		t.Fatalf("request %+v prompt %q", req, ag.prompts[0])
	}
	if recs, _ := j.List(); len(recs) != 1 || recs[0].OutputsToken != "upload-token" {
		t.Fatalf("journal %+v", recs)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
	if c := out.calls(); len(c) != 1 || c[0] != "/work/S1-1/"+domain.CollectedDir+"|upload-token" {
		t.Fatalf("returns %v", c)
	}
	body := ev.ofKind(protocol.EventCompleted)[0].body
	if !strings.Contains(body, `"outputs":{"returned":[{"id":"a1","name":"report.md"`) || !strings.Contains(body, `"reason":"symlink"`) {
		t.Fatalf("completed %s", body)
	}
	for _, e := range ev.ofKind(protocol.EventOutput) {
		if strings.Contains(e.body, "upload-token") {
			t.Fatal("the upload token reached the output")
		}
	}
}

// AC (KIN-132): a read-only run (a reviewer), an attempt without a token and a cancelled one return nothing.
func TestOutputsOnlyForWritingCurrentAttempts(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	out := &fakeOutputs{}
	x.Outputs = out
	ro := cliAssignment(domain.AgentClaude)
	ro.Role, ro.OutputsToken = domain.RoleReviewer, domain.NewSecret("t")
	if err := x.Assign(t.Context(), ro); err != nil {
		t.Fatal(err)
	}
	none := cliAssignment(domain.AgentClaude)
	none.Step = "S2"
	if err := x.Assign(t.Context(), none); err != nil {
		t.Fatal(err)
	}
	for i, r := range ag.prepared {
		if r.Outputs != "" {
			t.Fatalf("request %d has an outbox", i)
		}
	}
	cancelled := cliAssignment(domain.AgentClaude)
	cancelled.Step, cancelled.OutputsToken = "S3", domain.NewSecret("t")
	if err := x.Assign(t.Context(), cancelled); err != nil {
		t.Fatal(err)
	}
	x.Cancel("S3", cancelled.Fence, "stop")
	for i := range 3 {
		l.proc(i).end(domain.Exit{Signaled: true})
	}
	waitFor(t, "ends", func() bool { return len(ev.ofKind(protocol.EventFailed))+len(ev.ofKind(protocol.EventCompleted)) == 3 })
	if c := out.calls(); len(c) != 0 {
		t.Fatalf("returns %v", c)
	}
}

// AC (KIN-132): the watchdog stops an attempt whose outbox goes over its on-disk cap (fail-closed, with the reason).
func TestOutboxOverItsCapStopsTheAttempt(t *testing.T) {
	t.Parallel()
	x, l, _, _, _ := newCLIExecutor()
	x.QuotaEvery = 5 * time.Millisecond
	out := &fakeOutputs{over: "the outbox holds more than 256 MiB"}
	x.Outputs = out
	a := cliAssignment(domain.AgentClaude)
	a.OutputsToken = domain.NewSecret("t")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "SIGTERM", func() bool { return len(l.proc(0).sent()) > 0 })
	l.proc(0).end(domain.Exit{Signaled: true})
}

// AC (KIN-132): a runner that stops while the files upload reports nothing; the next one adopts the attempt and
// returns the files from the kept state directory with the token of its record.
func TestOutputsAreReturnedAfterARestart(t *testing.T) {
	t.Parallel()
	x, l, j, ev, _ := newCLIExecutor()
	out := &fakeOutputs{block: make(chan struct{})}
	x.Outputs = out
	a := cliAssignment(domain.AgentClaude)
	a.OutputsToken = domain.NewSecret("tok")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "upload started", func() bool { return len(out.calls()) == 1 })
	x.Close()
	if len(ev.ofKind(protocol.EventCompleted)) != 0 {
		t.Fatal("reported while uploading")
	}
	x2 := &Executor{Launcher: l, Journal: j, Events: ev, Agents: x.Agents, Outputs: &fakeOutputs{}}
	if err := x2.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "end", func() bool { return len(ev.ofKind(protocol.EventCompleted))+len(ev.ofKind(protocol.EventFailed)) == 1 })
	if c := x2.Outputs.(*fakeOutputs).calls(); len(c) != 1 || !strings.HasSuffix(c[0], "|tok") {
		t.Fatalf("returns after the restart %v", c)
	}
}

// AC (KIN-132 review): a cancel while the files upload stops the uploads; the end is reported with the files
// not returned, never held back.
func TestCancelDuringTheUploadReportsTheEnd(t *testing.T) {
	t.Parallel()
	x, l, _, ev, _ := newCLIExecutor()
	out := &fakeOutputs{block: make(chan struct{})}
	x.Outputs = out
	a := cliAssignment(domain.AgentClaude)
	a.OutputsToken = domain.NewSecret("tok")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "upload started", func() bool { return len(out.calls()) == 1 })
	x.Cancel(a.Step, a.Fence, "stop")
	waitFor(t, "end", func() bool { return len(ev.ofKind(protocol.EventCompleted))+len(ev.ofKind(protocol.EventFailed)) == 1 })
	evs := append(ev.ofKind(protocol.EventCompleted), ev.ofKind(protocol.EventFailed)...)
	if !strings.Contains(evs[0].body, `"lost":"`) {
		t.Fatalf("end %s", evs[0].body)
	}
}
