package protocol

import (
	"errors"
	"fmt"
	"slices"
)

// Command gating (KIN-231). A runner lists the command kinds it implements in Capabilities.Commands and its agent
// version in Capabilities.AgentVersion. The Control Plane never queues a kind the runner did not advertise: an older
// runner would ACK and silently ignore it. A runner that predates the list (no Commands) implements exactly
// LegacyCommands. New kinds are never added to the legacy set: they are advertised.

// MaxCommands bounds Capabilities.Commands.
const MaxCommands = 32

// ErrAgentUpdateRequired: the runner's agent does not implement a command kind; it must be updated first.
var ErrAgentUpdateRequired = errors.New("agent update required")

// UnsupportedCommandError is ErrAgentUpdateRequired for one runner and command kind.
type UnsupportedCommandError struct {
	RunnerID string
	Kind     string
}

func (e *UnsupportedCommandError) Error() string {
	return fmt.Sprintf("runner %s does not implement %s: %v", e.RunnerID, e.Kind, ErrAgentUpdateRequired)
}

// Unwrap makes errors.Is(err, ErrAgentUpdateRequired) true.
func (e *UnsupportedCommandError) Unwrap() error { return ErrAgentUpdateRequired }

// LegacyCommands are the command kinds of every runner release before KIN-231 (it never grows).
func LegacyCommands() []string {
	return []string{CommandAssign, CommandCancel, CommandConfigUpdate, CommandNetworkTest, CommandUsageRefresh,
		CommandMirrorsPrune, CommandWorkloadsApply, CommandWorkloadsAction}
}

// SupportsCommand reports whether a runner that advertised these kinds (nil: a runner that predates advertising)
// implements kind.
func SupportsCommand(advertised []string, kind string) bool {
	if advertised == nil {
		return slices.Contains(LegacyCommands(), kind)
	}
	return slices.Contains(advertised, kind)
}

// ValidateCommands checks an advertised list: at most MaxCommands well-formed, unique kinds.
func ValidateCommands(kinds []string) error {
	if len(kinds) > MaxCommands {
		return fmt.Errorf("%w: too many commands", ErrChannelField)
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		if !kindRE.MatchString(k) || len(k) > MaxIDLen {
			return fmt.Errorf("%w: command kind", ErrChannelField)
		}
		if seen[k] {
			return fmt.Errorf("%w: duplicate command kind", ErrChannelField)
		}
		seen[k] = true
	}
	return nil
}
