package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

const decisionFile = `{"version":1, "kind":"choice","question":"Use hunter2-proxy-pass?",` +
	`"options":[{"id":"a","label":"Yes"},{"id":"b","label":"No"}],"recommended":"b"}`

// decisionAttempt runs one CLI attempt with an outbox whose collected decision request is raw (why: the adapter could
// not read it) and returns the end's kind and body and the attempt's output.
func decisionAttempt(t *testing.T, out *fakeOutputs, raw string, mutate func(*fakeAgents)) (string, string, string, *fakeAgents) {
	t.Helper()
	if raw != "" {
		out.decision = []byte(raw)
	}
	kind, body, output, _, ag := trackerAttemptWith(t, out, "", mutate)
	return kind, body, output, ag
}

// KIN-480: the runner's bound is the Control Plane's.
func TestDecisionBoundMatchesTheProtocol(t *testing.T) {
	t.Parallel()
	if domain.MaxDecisionBytes != protocol.MaxDecisionBytes {
		t.Fatalf("runner %d, protocol %d", domain.MaxDecisionBytes, protocol.MaxDecisionBytes)
	}
}

// AC (KIN-480): the agent is told how to ask for a decision; the request collected from its outbox reaches the completed
// attempt's agent report, compact and masked string by string.
func TestDecisionRequestReachesTheCompletedReport(t *testing.T) {
	t.Parallel()
	out := &fakeOutputs{}
	kind, body, output, ag := decisionAttempt(t, out, decisionFile, nil)
	if kind != protocol.EventCompleted {
		t.Fatalf("%s %s", kind, body)
	}
	path := "/work/S1-1/" + domain.OutputsDir + "/" + domain.DecisionRequestFile
	if p := ag.prompts[0]; !strings.Contains(p, "$"+domain.DecisionRequestEnv) || !strings.Contains(p, path) {
		t.Fatalf("prompt %q", p)
	}
	if r := out.decided; len(r) != 1 || r[0] != "/work/S1-1/"+domain.CollectedDir {
		t.Fatalf("read from %v", r)
	}
	var done protocol.Completed
	if err := json.Unmarshal([]byte(body), &done); err != nil || done.Agent == nil {
		t.Fatal(err)
	}
	var got struct {
		Kind, Question, Recommended string
		Options                     []struct{ ID, Label string }
	}
	if err := json.Unmarshal(done.Agent.Decision, &got); err != nil || got.Kind != "choice" || len(got.Options) != 2 ||
		got.Recommended != "b" || !strings.HasPrefix(got.Question, "Use ") || strings.Contains(body, "hunter2") {
		t.Fatalf("decision %s (%v)", done.Agent.Decision, err)
	}
	if strings.Contains(output, "[decision request]") {
		t.Fatalf("a warning for a good file: %q", output)
	}
}

// AC (KIN-480): a malformed, oversized or unsafe request is not sent; a warning goes to the attempt's output.
func TestBadDecisionRequestIsIgnoredWithAWarning(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ raw, why, warn string }{
		"malformed": {`{"version":1,"kind":"confirm","question":"q","step":"S9"}`, "", domain.DecisionMalformed},
		"version":   {`{"version":2,"kind":"confirm","question":"q"}`, "", domain.DecisionVersion},
		"symlink":   {"", domain.SkipSymlink, domain.SkipSymlink},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			kind, body, output, _ := decisionAttempt(t, &fakeOutputs{decideW: tc.why}, tc.raw, nil)
			if kind != protocol.EventCompleted || strings.Contains(body, `"decision"`) {
				t.Fatalf("%s %s", kind, body)
			}
			if !strings.Contains(output, "[decision request] ignored: "+tc.warn) {
				t.Fatalf("no warning in %q", output)
			}
		})
	}
}

// KIN-480: a failed run asks nothing, and lost outputs are not read.
func TestDecisionRequestOnlyWithACompletedRun(t *testing.T) {
	t.Parallel()
	kind, body, _, _ := decisionAttempt(t, &fakeOutputs{}, decisionFile, func(ag *fakeAgents) {
		ag.result.Failure = &domain.AgentFailure{Code: domain.FailureCLI, Message: "boom"}
	})
	if kind != protocol.EventFailed || strings.Contains(body, `"decision"`) {
		t.Fatalf("%s %s", kind, body)
	}
	out := &fakeOutputs{lost: "the outbox was not collected"}
	kind, body, _, _ = decisionAttempt(t, out, decisionFile, nil)
	if kind != protocol.EventCompleted || strings.Contains(body, `"decision"`) || len(out.decided) != 0 {
		t.Fatalf("%s %s read %v", kind, body, out.decided)
	}
}

// KIN-480: the decision request is kept over the tracker actions and the answer when the event must shrink.
func TestFitResultKeepsTheDecisionRequest(t *testing.T) {
	t.Parallel()
	rep := &protocol.AgentReport{Result: strings.Repeat("\x01", protocol.MaxBodyBytes), Decision: json.RawMessage(decisionFile),
		TrackerActions: json.RawMessage(`"` + strings.Repeat("a", protocol.MaxBodyBytes) + `"`)}
	fitResult(rep)
	if string(rep.Decision) != decisionFile || rep.TrackerActions != nil {
		t.Fatalf("decision %s, actions %d bytes", rep.Decision, len(rep.TrackerActions))
	}
}
