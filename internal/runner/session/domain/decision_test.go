package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const goodDecision = `{"version":1,"kind":"choice","question":"Which store?","options":[` +
	`{"id":"sqlite","label":"SQLite"},{"id":"files","label":"Files","detail":"one per task"}],"recommended":"sqlite"}`

// KIN-480: the runner sends a decision request only when it passes the Control Plane's report-level bounds (size,
// UTF-8, strict JSON, version); the content (question, options) is checked by the Control Plane.
func TestCheckDecisionRequest(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in, reason string
	}{
		"good":              {goodDecision, ""},
		"confirm":           {`{"version":1,"kind":"confirm","question":"Drop the table?"}`, ""},
		"bad content":       {`{"version":1,"kind":"vote","question":"","options":[7]}`, ""}, // the CP refuses it with a reason
		"empty":             {"", DecisionEmpty},
		"blank":             {"\n ", DecisionEmpty},
		"too large":         {goodDecision + strings.Repeat(" ", MaxDecisionBytes), DecisionTooLarge},
		"too large escaped": {`{"version":1,"kind":"confirm","question":"` + strings.Repeat("<", MaxDecisionBytes/3) + `"}`, DecisionTooLarge},
		"not json":          {"choose sqlite", DecisionMalformed},
		"unknown field":     {`{"version":1,"kind":"confirm","question":"q","task":"other"}`, DecisionMalformed},
		"trailing data":     {goodDecision + "{}", DecisionMalformed},
		"invalid utf-8":     {`{"version":1,"kind":"confirm","question":"` + "\xff" + `"}`, DecisionMalformed},
		"options object":    {`{"version":1,"kind":"choice","question":"q","options":{}}`, DecisionMalformed},
		"no version":        {`{"kind":"confirm","question":"q"}`, DecisionVersion},
		"version 2":         {`{"version":2,"kind":"confirm","question":"q"}`, DecisionVersion},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, reason := CheckDecisionRequest([]byte(tc.in))
			if reason != tc.reason {
				t.Fatalf("reason %q, want %q", reason, tc.reason)
			}
			if reason != "" {
				if out != nil {
					t.Fatalf("a refused file is sent: %s", out)
				}
				return
			}
			if !json.Valid(out) || len(out) > MaxDecisionBytes || bytes.ContainsAny(out, "\n<>&") {
				t.Fatalf("not compact, escaped and bounded: %q", out)
			}
		})
	}
}

// KIN-480: every string is masked decoded (a secret written with JSON escapes too), the result is checked again.
func TestMaskDecisionRequest(t *testing.T) {
	t.Parallel()
	in := []byte(`{"version":1,"kind":"confirm","question":"use \u0073ecret <y>?"}`)
	up := func(s string) string { return strings.ReplaceAll(s, "secret", "***") }
	out, why := MaskDecisionRequest(in, up)
	if why != "" || string(out) != `{"kind":"confirm","question":"use *** \u003cy\u003e?","version":1}` {
		t.Fatalf("%s (%s)", out, why)
	}
	grow := func(s string) string { return s + strings.Repeat("z", MaxDecisionBytes) }
	if out, why := MaskDecisionRequest(in, grow); out != nil || why != DecisionTooLarge {
		t.Fatalf("grown: %d bytes (%s)", len(out), why)
	}
}

func FuzzCheckDecisionRequest(f *testing.F) {
	for _, s := range []string{goodDecision, "", "{}", `{"version":1,"options":[1]}`, "\xff"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		out, reason := CheckDecisionRequest(in)
		if reason != "" {
			if out != nil {
				t.Fatalf("refused (%s) but sent", reason)
			}
			return
		}
		again, why := CheckDecisionRequest(out)
		if why != "" || !bytes.Equal(again, out) || len(out) > MaxDecisionBytes {
			t.Fatalf("not stable: %q → %q (%s)", out, again, why)
		}
	})
}

// The agent is told where to write the request, its format, its rules and that it must stop after writing it.
func TestDecisionPrompt(t *testing.T) {
	t.Parallel()
	got := DecisionPrompt("/state/outputs/.decision-request.json")
	for _, want := range []string{"$" + DecisionRequestEnv, "/state/outputs/.decision-request.json", `"version":1`,
		"choice", "confirm", "recommended", "stop", "8 KiB", "plain text"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}
