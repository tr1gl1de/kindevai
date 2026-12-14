package protocol

import (
	"strings"
	"testing"
)

// KIN-232: the version of agent.update is a strict release X.Y.Z; nothing else (a URL, a "v", a pre-release) passes.
func TestParseVersion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"1.4.0", true}, {"0.0.1", true}, {"10.20.300", true},
		{"v1.4.0", false}, {"1.4", false}, {"1.4.0-rc1", false}, {"01.4.0", false}, {"1.4.0 ", false},
		{"dev", false}, {"dev-abc1234", false}, {"", false}, {"1234567.0.0", false},
		{"https://evil.example/1.4.0", false}, {"../1.4.0", false},
	} {
		v, ok := ParseVersion(tc.in)
		if ok != tc.ok {
			t.Errorf("ParseVersion(%q) ok = %v, want %v", tc.in, ok, tc.ok)
		}
		if ok && v.String() != tc.in {
			t.Errorf("ParseVersion(%q).String() = %q", tc.in, v.String())
		}
	}
	a, _ := ParseVersion("1.10.0")
	b, _ := ParseVersion("1.9.9")
	if a.Compare(b) != 1 || b.Compare(a) != -1 || a.Compare(a) != 0 {
		t.Fatal("Compare is not numeric")
	}
}

func TestAgentUpdateValidate(t *testing.T) {
	t.Parallel()
	ok := AgentUpdate{RequestID: "req1", Version: "1.4.0"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, u := range map[string]AgentUpdate{
		"no request id":    {Version: "1.4.0"},
		"long request id":  {RequestID: strings.Repeat("a", MaxIDLen+1), Version: "1.4.0"},
		"slash request id": {RequestID: "a/b", Version: "1.4.0"},
		"dev version":      {RequestID: "r", Version: "dev"},
		"v prefix":         {RequestID: "r", Version: "v1.4.0"},
		"url":              {RequestID: "r", Version: "https://x/1.4.0"},
	} {
		if err := u.Validate(); err == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
}

func TestAgentUpdateResultValidate(t *testing.T) {
	t.Parallel()
	ok := AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: UpdateRolledBack,
		Error: "the new agent did not connect within 2m0s", At: "2026-12-11T10:00:00Z"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*AgentUpdateResult){
		"status":      func(r *AgentUpdateResult) { r.Status = "done" },
		"request id":  func(r *AgentUpdateResult) { r.RequestID = "" },
		"version":     func(r *AgentUpdateResult) { r.Version = "x" },
		"from":        func(r *AgentUpdateResult) { r.From = strings.Repeat("1", 65) },
		"from ctrl":   func(r *AgentUpdateResult) { r.From = "1.4.0\n" },
		"error long":  func(r *AgentUpdateResult) { r.Error = strings.Repeat("e", MaxUpdateError+1) },
		"error ctrl":  func(r *AgentUpdateResult) { r.Error = "a\x1b[31mb" },
		"at":          func(r *AgentUpdateResult) { r.At = "yesterday" },
		"error utf-8": func(r *AgentUpdateResult) { r.Error = "a\xffb" },
	} {
		r := ok
		mut(&r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
}

func TestAgentUpdateIsNotLegacy(t *testing.T) {
	t.Parallel()
	if SupportsCommand(nil, CommandAgentUpdate) {
		t.Fatal("a legacy runner must never get agent.update")
	}
}

func TestSanitizeUpdateError(t *testing.T) {
	t.Parallel()
	got := SanitizeUpdateError("bad\x1b[0m\nthing " + strings.Repeat("é", 300))
	if len(got) > MaxUpdateError {
		t.Fatalf("len %d", len(got))
	}
	r := AgentUpdateResult{RequestID: "r", Version: "1.0.0", Status: UpdateFailed, Error: got, At: "2026-12-11T10:00:00Z"}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}
