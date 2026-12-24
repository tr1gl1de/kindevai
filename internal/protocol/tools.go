package protocol

// The panel's tools in a CLI run (KIN-648, KB KIN-A-14). The Control Plane may name its MCP server (Streamable HTTP,
// KIN-644) in an assignment: the runner connects the CLI to it for this run only and permits just the listed tools,
// also in a read-only run (a chat turn). The token is the run's own, added right before sending like Credential and
// never stored; the runner keeps it in memory and in the CLI's environment, never on the command line or on disk.
// The CLI reaches URL the way it reaches the network: through the host's or the strict profile's proxy, so a strict
// profile with an allowlist must allow the panel's host, and a loopback address is unreachable from the sandbox. A
// server that cannot be reached or refuses the token leaves the run without the tools; it does not fail.

// PanelTools is Assign.Tools.
type PanelTools struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	// Names are the server's tools the run may call, at most MaxPanelTools.
	Names []string `json:"names"`
}

// CapabilityTools is advertised in Capabilities.Commands by a runner that handles Assign.Tools. It is not a command; a
// runner that predates it is never sent the field.
const CapabilityTools = "execution.assign.tools"

// ForRunner is a as a runner that advertised these commands gets it: without Tools unless it advertised
// CapabilityTools.
func (a Assign) ForRunner(advertised []string) Assign {
	if !SupportsCommand(advertised, CapabilityTools) {
		a.Tools = nil
	}
	return a
}
