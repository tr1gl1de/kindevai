package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const goodTracker = `{"version":1,"actions":[{"kind":"close","issue":"KIN-7","commit":"` +
	"0123456789abcdef0123456789abcdef01234567" + `","text":"verified"}]}`

// KIN-478: the runner sends a tracker actions file only when it passes the Control Plane's report-level bounds; any
// other file is ignored with its reason.
func TestCheckTrackerActions(t *testing.T) {
	t.Parallel()
	many := `{"version":1,"actions":[` + strings.TrimSuffix(strings.Repeat(`{"kind":"comment","issue":"KIN-1","text":"x"},`, MaxTrackerActions+1), ",") + `]}`
	for name, tc := range map[string]struct {
		in, reason string
	}{
		"good":                 {goodTracker, ""},
		"good, spaced":         {"\n" + strings.ReplaceAll(goodTracker, ",", " ,\n ") + "\n", ""},
		"no actions":           {`{"version":1,"actions":[]}`, ""},
		"per-action errors":    {`{"version":1,"actions":[{"kind":"reopen","issue":"X","extra":1},7]}`, ""}, // the CP rejects them one by one
		"empty":                {"", TrackerEmpty},
		"blank":                {" \n\t", TrackerEmpty},
		"too large":            {`{"version":1,"actions":[]}` + strings.Repeat(" ", MaxTrackerActionsBytes), TrackerTooLarge},
		"too large escaped":    {`{"version":1,"actions":[{"kind":"comment","issue":"KIN-1","text":"` + strings.Repeat("<", MaxTrackerActionsBytes/3) + `"}]}`, TrackerTooLarge},
		"not json":             {"close KIN-7", TrackerMalformed},
		"array":                {`[{"kind":"close"}]`, TrackerMalformed},
		"unknown top field":    {`{"version":1,"actions":[],"task":"other"}`, TrackerMalformed},
		"trailing data":        {goodTracker + `{"version":1,"actions":[]}`, TrackerMalformed},
		"trailing garbage":     {goodTracker + "x", TrackerMalformed},
		"invalid utf-8":        {`{"version":1,"actions":[{"kind":"comment","issue":"KIN-1","text":"` + "\xff" + `"}]}`, TrackerMalformed},
		"actions not an array": {`{"version":1,"actions":{}}`, TrackerMalformed},
		"no version":           {`{"actions":[]}`, TrackerVersion},
		"version 2":            {`{"version":2,"actions":[]}`, TrackerVersion},
		"version string":       {`{"version":"1","actions":[]}`, TrackerMalformed},
		"too many":             {many, TrackerTooMany},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, reason := CheckTrackerActions([]byte(tc.in))
			if reason != tc.reason {
				t.Fatalf("reason %q, want %q", reason, tc.reason)
			}
			if reason != "" {
				if out != nil {
					t.Fatalf("a refused file is sent: %s", out)
				}
				return
			}
			if !json.Valid(out) || len(out) > MaxTrackerActionsBytes || bytes.ContainsAny(out, "\n<>&") {
				t.Fatalf("not compact, escaped and bounded: %q", out)
			}
		})
	}
}

// The bytes sent are the file's JSON as the Control Plane decodes it (compact; nothing changes in what it says).
func TestCheckTrackerActionsKeepsTheContent(t *testing.T) {
	t.Parallel()
	in := "{ \"version\": 1,\n \"actions\": [ {\"kind\":\"comment\",\"issue\":\"KIN-7\",\"text\":\"a <b> & c\"} ] }\n"
	out, reason := CheckTrackerActions([]byte(in))
	if reason != "" {
		t.Fatal(reason)
	}
	var a, b any
	if err := json.Unmarshal([]byte(in), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if !bytes.Equal(ja, jb) {
		t.Fatalf("content changed: %s → %s", ja, jb)
	}
}

func FuzzCheckTrackerActions(f *testing.F) {
	for _, s := range []string{goodTracker, "", "{}", `{"version":1,"actions":[1,2]}`, `{"version":1}` + "\x00", "\xff"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		out, reason := CheckTrackerActions(in)
		if reason != "" {
			if out != nil {
				t.Fatalf("refused (%s) but sent", reason)
			}
			return
		}
		if !json.Valid(out) || len(out) > MaxTrackerActionsBytes {
			t.Fatalf("sent %q", out)
		}
		again, why := CheckTrackerActions(out)
		if why != "" || !bytes.Equal(again, out) {
			t.Fatalf("not stable: %q → %q (%s)", out, again, why)
		}
	})
}

// The agent is told where to write the file, in what format and under which rules.
func TestTrackerActionsPrompt(t *testing.T) {
	t.Parallel()
	got := TrackerActionsPrompt("/state/outputs/.tracker-actions.json")
	for _, want := range []string{"$" + TrackerActionsEnv, "/state/outputs/.tracker-actions.json", `"version":1`,
		"close", "stage", "comment", "commit", "names the issue", "10 actions", "16 KiB", "no access"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

// KIN-478 review: masking works on the decoded strings (keys and values), keeps the structure and numbers, and the
// result is checked again (a mask that grows the file past the bound refuses it).
func TestMaskTrackerActions(t *testing.T) {
	t.Parallel()
	in := []byte(`{"version":1,"actions":[{"kind":"comment","issue":"KIN-7","text":"x \u0073ecret <y>"}]}`)
	up := func(s string) string { return strings.ReplaceAll(s, "secret", "***") }
	out, why := MaskTrackerActions(in, up)
	if why != "" || string(out) != `{"actions":[{"issue":"KIN-7","kind":"comment","text":"x *** \u003cy\u003e"}],"version":1}` {
		t.Fatalf("%s (%s)", out, why)
	}
	grow := func(s string) string { return s + strings.Repeat("z", MaxTrackerActionsBytes) }
	if out, why := MaskTrackerActions(in, grow); out != nil || why != TrackerTooLarge {
		t.Fatalf("grown: %d bytes (%s)", len(out), why)
	}
	if out, why := MaskTrackerActions([]byte("{"), up); out != nil || why != TrackerMalformed {
		t.Fatalf("malformed: %s (%s)", out, why)
	}
}
