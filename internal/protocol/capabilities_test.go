package protocol

import (
	"slices"
	"testing"
)

// KIN-405: one list of the tools a plan step may need; the runner probes each of them.
func TestStepCapabilitiesAreTheKnownTools(t *testing.T) {
	t.Parallel()
	want := []string{"docker", "git", "go", "make", "node", "npm", "python3"}
	if got := StepCapabilities(); !slices.Equal(got, want) {
		t.Fatalf("StepCapabilities() = %v, want %v", got, want)
	}
	got := StepCapabilities()
	got[0] = "x"
	if StepCapabilities()[0] != "docker" {
		t.Fatal("StepCapabilities returns the shared slice")
	}
	for _, c := range want {
		if !KnownStepCapability(c) {
			t.Errorf("KnownStepCapability(%q) = false", c)
		}
	}
	for _, c := range []string{"", "rust", "node-foo", "claude", "Node"} {
		if KnownStepCapability(c) {
			t.Errorf("KnownStepCapability(%q) = true", c)
		}
	}
}

func TestKnownStepCapabilitiesKeepsOrderAndDropsTheRest(t *testing.T) {
	t.Parallel()
	if got := KnownStepCapabilities([]string{"rust", "node", "go", "node-foo"}); !slices.Equal(got, []string{"node", "go"}) {
		t.Fatalf("KnownStepCapabilities = %v", got)
	}
	if got := KnownStepCapabilities(nil); got == nil || len(got) != 0 {
		t.Fatalf("KnownStepCapabilities(nil) = %#v, want empty", got)
	}
}

func TestProbedToolsAreTheAICLIsAndTheStepCapabilities(t *testing.T) {
	t.Parallel()
	want := []string{"claude", "codex", "docker", "git", "go", "make", "node", "npm", "python3"}
	if got := ProbedTools(); !slices.Equal(got, want) {
		t.Fatalf("ProbedTools() = %v, want %v", got, want)
	}
	if got := ToolVersionArgs("go"); !slices.Equal(got, []string{"version"}) {
		t.Errorf("go version args = %v", got)
	}
	if got := ToolVersionArgs("node"); !slices.Equal(got, []string{"--version"}) {
		t.Errorf("node version args = %v", got)
	}
}
