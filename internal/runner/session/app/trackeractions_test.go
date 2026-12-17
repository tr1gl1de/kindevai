package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

const trackerFile = `{"version":1, "actions":[{"kind":"comment","issue":"KIN-7","text":"done with hunter2-proxy-pass"}]}`

// trackerAttempt runs one CLI attempt with an outbox whose collected tracker actions file is raw (why: the adapter
// could not read it) and returns the end's kind and body and the attempt's output.
func trackerAttempt(t *testing.T, raw, why string, mutate func(*fakeAgents)) (string, string, string, *fakeOutputs, *fakeAgents) {
	t.Helper()
	return trackerAttemptWith(t, &fakeOutputs{trackerW: why}, raw, mutate)
}

func trackerAttemptWith(t *testing.T, out *fakeOutputs, raw string, mutate func(*fakeAgents)) (string, string, string, *fakeOutputs, *fakeAgents) {
	t.Helper()
	x, l, _, ev, ag := newCLIExecutor()
	x.KnownSecrets = func() []string { return []string{"hunter2-proxy-pass", `p<a>&"s\w`} }
	if raw != "" {
		out.tracker = []byte(raw)
	}
	x.Outputs = out
	if mutate != nil {
		mutate(ag)
	}
	a := cliAssignment(domain.AgentClaude)
	a.OutputsToken = domain.NewSecret("upload-token")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "end", func() bool {
		return len(ev.ofKind(protocol.EventCompleted))+len(ev.ofKind(protocol.EventFailed)) == 1
	})
	kind, body := protocol.EventCompleted, ""
	if e := ev.ofKind(protocol.EventCompleted); len(e) == 1 {
		body = e[0].body
	} else {
		kind, body = protocol.EventFailed, ev.ofKind(protocol.EventFailed)[0].body
	}
	var output strings.Builder
	for _, e := range ev.ofKind(protocol.EventOutput) {
		output.WriteString(e.body)
	}
	return kind, body, output.String(), out, ag
}

// KIN-478: the runner's bounds are the Control Plane's.
func TestTrackerActionBoundsMatchTheProtocol(t *testing.T) {
	t.Parallel()
	if domain.MaxTrackerActionsBytes != protocol.MaxTrackerActionsBytes {
		t.Fatalf("runner %d, protocol %d", domain.MaxTrackerActionsBytes, protocol.MaxTrackerActionsBytes)
	}
}

// AC (KIN-478): the agent is told where and how to write its tracker actions; the file collected from its outbox
// reaches the completed attempt's agent report, compact and masked, read from the attempt's own collected directory.
func TestTrackerActionsReachTheCompletedReport(t *testing.T) {
	t.Parallel()
	kind, body, output, out, ag := trackerAttempt(t, trackerFile, "", nil)
	if kind != protocol.EventCompleted {
		t.Fatalf("%s %s", kind, body)
	}
	path := "/work/S1-1/" + domain.OutputsDir + "/" + domain.TrackerActionsFile
	if p := ag.prompts[0]; !strings.Contains(p, "$"+domain.TrackerActionsEnv) || !strings.Contains(p, path) {
		t.Fatalf("prompt %q", p)
	}
	if r := out.read; len(r) != 1 || r[0] != "/work/S1-1/"+domain.CollectedDir {
		t.Fatalf("read from %v", r)
	}
	var done protocol.Completed
	if err := json.Unmarshal([]byte(body), &done); err != nil || done.Agent == nil {
		t.Fatal(err)
	}
	got := string(done.Agent.TrackerActions)
	if !strings.HasPrefix(got, `{"actions":[{"issue":"KIN-7","kind":"comment","text":"done with `) ||
		!strings.HasSuffix(got, `"}],"version":1}`) ||
		strings.Contains(body, "hunter2-proxy-pass") || !json.Valid(done.Agent.TrackerActions) {
		t.Fatalf("tracker actions %s", got)
	}
	if strings.Contains(output, "[tracker actions]") {
		t.Fatalf("a warning for a good file: %q", output)
	}
}

// AC (KIN-478): a malformed, oversized or unsafe file is ignored with a warning in the attempt's output; the attempt
// itself still completes.
func TestBadTrackerActionsFileIsIgnoredWithAWarning(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ raw, why, warn string }{
		"malformed": {`{"version":1,"actions":[],"task":"T9"}`, "", domain.TrackerMalformed},
		"version":   {`{"version":3,"actions":[]}`, "", domain.TrackerVersion},
		"too large": {`{"version":1,"actions":[]}` + strings.Repeat(" ", domain.MaxTrackerActionsBytes), "", domain.TrackerTooLarge},
		"symlink":   {"", domain.SkipSymlink, domain.SkipSymlink},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			kind, body, output, _, _ := trackerAttempt(t, tc.raw, tc.why, nil)
			if kind != protocol.EventCompleted || strings.Contains(body, "trackerActions") {
				t.Fatalf("%s %s", kind, body)
			}
			if !strings.Contains(output, "[tracker actions] ignored: "+tc.warn) {
				t.Fatalf("no warning in %q", output)
			}
		})
	}
}

// KIN-478: a failed CLI run asks for nothing (its work is not done); no file, no report and no warning.
func TestTrackerActionsOnlyWithACompletedRun(t *testing.T) {
	t.Parallel()
	kind, body, _, _, _ := trackerAttempt(t, trackerFile, "", func(ag *fakeAgents) {
		ag.result.Failure = &domain.AgentFailure{Code: domain.FailureCLI, Message: "boom"}
	})
	if kind != protocol.EventFailed || strings.Contains(body, "trackerActions") {
		t.Fatalf("%s %s", kind, body)
	}
	kind, body, output, _, _ := trackerAttempt(t, "", "", nil)
	if kind != protocol.EventCompleted || strings.Contains(body, "trackerActions") || strings.Contains(output, "[tracker actions]") {
		t.Fatalf("%s %s %q", kind, body, output)
	}
}

// KIN-478: an attempt without an outbox (no upload token, a reviewer) is not told about tracker actions and nothing is
// read for it.
func TestNoTrackerActionsWithoutAnOutbox(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	out := &fakeOutputs{tracker: []byte(trackerFile)}
	x.Outputs = out
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
	if strings.Contains(ag.prompts[0], domain.TrackerActionsEnv) || len(out.read) != 0 ||
		strings.Contains(ev.ofKind(protocol.EventCompleted)[0].body, "trackerActions") {
		t.Fatalf("prompt %q read %v", ag.prompts[0], out.read)
	}
}

// KIN-478: a full tracker actions file and a long final answer still fit the channel's event limit: the answer is cut,
// the actions are kept.
func TestTrackerActionsFitTheEventWithALongAnswer(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("a", domain.MaxTrackerText-100)
	var items []string
	for range 3 {
		items = append(items, `{"kind":"comment","issue":"KIN-7","text":"`+text+`"}`)
	}
	raw := `{"version":1,"actions":[` + strings.Join(items, ",") + `]}`
	kind, body, _, _, _ := trackerAttempt(t, raw, "", func(ag *fakeAgents) {
		ag.result.Text = strings.Repeat("\x01", 2*protocol.MaxAgentResult)
	})
	var done protocol.Completed
	if err := json.Unmarshal([]byte(body), &done); err != nil || done.Agent == nil {
		t.Fatal(err)
	}
	if kind != protocol.EventCompleted || len(body) > protocol.MaxBodyBytes || len(done.Agent.TrackerActions) != len(raw) {
		t.Fatalf("%s: body %d bytes, actions %d bytes", kind, len(body), len(done.Agent.TrackerActions))
	}
}

// KIN-478: should the rest of a report ever leave no room, the tracker actions are dropped rather than the event lost.
func TestFitResultDropsTrackerActionsLast(t *testing.T) {
	t.Parallel()
	rep := &protocol.AgentReport{Result: "answer", TrackerActions: json.RawMessage(`"` + strings.Repeat("a", protocol.MaxBodyBytes) + `"`)}
	fitResult(rep)
	if rep.Result != "" || rep.TrackerActions != nil {
		t.Fatalf("result %q, actions %d bytes", rep.Result, len(rep.TrackerActions))
	}
	keep := json.RawMessage(trackerFile)
	rep = &protocol.AgentReport{Result: "answer", TrackerActions: keep}
	if fitResult(rep); rep.Result != "answer" || string(rep.TrackerActions) != trackerFile {
		t.Fatalf("cut a report that fits: %+v", rep)
	}
}

// KIN-478 review: secrets are masked in the decoded string values, so neither JSON escapes hide one nor masking breaks
// the file: prose the redaction rules touch still goes out as a valid file with its structure.
func TestTrackerActionsAreMaskedValueByValue(t *testing.T) {
	t.Parallel()
	raw := `{"version":1,"actions":[` +
		`{"kind":"comment","issue":"KIN-7","text":"Fixed Bearer token parsing"},` +
		`{"kind":"comment","issue":"KIN-7","text":"rotated the password: done"},` +
		`{"kind":"comment","issue":"KIN-7","text":"leaked \u0068unter2-proxy-pass here"},` +
		`{"kind":"comment","issue":"KIN-7","text":"and p<a>&\"s\\w too"}]}`
	kind, body, output, _, _ := trackerAttempt(t, raw, "", nil)
	var done protocol.Completed
	if err := json.Unmarshal([]byte(body), &done); err != nil || done.Agent == nil || kind != protocol.EventCompleted {
		t.Fatalf("%s %s %v", kind, body, err)
	}
	var got struct {
		Version int `json:"version"`
		Actions []struct{ Kind, Issue, Text string }
	}
	if err := json.Unmarshal(done.Agent.TrackerActions, &got); err != nil || got.Version != 1 || len(got.Actions) != 4 {
		t.Fatalf("tracker actions %s (%v); output %q", done.Agent.TrackerActions, err, output)
	}
	for i, a := range got.Actions {
		if a.Kind != "comment" || a.Issue != "KIN-7" || strings.Contains(a.Text, "hunter2") || strings.Contains(a.Text, `p<a>&"s\w`) {
			t.Errorf("action %d: %+v", i, a)
		}
	}
	if !strings.HasPrefix(got.Actions[0].Text, "Fixed Bearer token") || !strings.HasPrefix(got.Actions[1].Text, "rotated the password") ||
		!strings.HasPrefix(got.Actions[2].Text, "leaked ") || !strings.HasPrefix(got.Actions[3].Text, "and ") {
		t.Fatalf("texts %+v", got.Actions)
	}
}

// KIN-478 review: files that were not collected (or whose return was lost) are not read for tracker actions either.
func TestNoTrackerActionsWhenTheOutputsAreLost(t *testing.T) {
	t.Parallel()
	kind, body, _, out, _ := trackerAttemptWith(t, &fakeOutputs{lost: "the outbox was not collected"}, trackerFile, nil)
	if kind != protocol.EventCompleted || strings.Contains(body, "trackerActions") || len(out.read) != 0 {
		t.Fatalf("%s %s read %v", kind, body, out.read)
	}
}
