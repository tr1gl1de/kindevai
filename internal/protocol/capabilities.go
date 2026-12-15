package protocol

import "slices"

// Step capabilities (KIN-405, KB KIN-A-15 routing): the tools a plan step may say it needs. It is one list for both
// sides: the runner probes each of them (Capabilities.Tools) and the Control Plane accepts only these in a new plan
// (an unknown one is dropped with a note) and ignores anything else in a stored plan when it places a step, so that a
// free-form capability can never hold a step forever. Kept sorted.
var stepCapabilities = []string{"docker", "git", "go", "make", "node", "npm", "python3"}

// AI CLIs the runner probes besides the step capabilities (routing picks them per role, not per step).
var probedCLIs = []string{"claude", "codex"}

// StepCapabilities returns the known step capabilities, sorted (a copy).
func StepCapabilities() []string { return slices.Clone(stepCapabilities) }

// KnownStepCapability reports whether c is a known step capability.
func KnownStepCapability(c string) bool {
	_, ok := slices.BinarySearch(stepCapabilities, c)
	return ok
}

// KnownStepCapabilities returns the known capabilities of caps in their order (never nil).
func KnownStepCapabilities(caps []string) []string {
	out := make([]string, 0, len(caps))
	for _, c := range caps {
		if KnownStepCapability(c) {
			out = append(out, c)
		}
	}
	return out
}

// ProbedTools is what a runner looks for on PATH: the AI CLIs, then the step capabilities.
func ProbedTools() []string { return append(slices.Clone(probedCLIs), stepCapabilities...) }

// ToolVersionArgs is the fixed argument list that prints a probed tool's version.
func ToolVersionArgs(tool string) []string {
	if tool == "go" {
		return []string{"version"} // go has no --version flag
	}
	return []string{"--version"}
}
