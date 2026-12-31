package main

import "github.com/tr1gl1de/kindevai/internal/protocol"

// advertisedCommands are the command kinds this runner's handlers implement (KIN-231): the Control Plane sends no
// other kind. Keep it in step with the handlers wired in run (ch.Commands).
func advertisedCommands(ciWorkloads, selfUpdate, cliInstall bool) []string {
	kinds := []string{protocol.CommandAssign, protocol.CommandCancel, protocol.CommandConfigUpdate,
		protocol.CommandNetworkTest, protocol.CommandUsageRefresh, protocol.CommandMirrorsPrune,
		protocol.CommandEgressCheck, protocol.CommandSessionsPurge, protocol.CommandReadsForget,
		protocol.CapabilityReads, // not a command: this runner handles Assign.Reads (KIN-329)
		protocol.CapabilityMerge, // nor this: it handles Assign.Merge (KIN-389)
		protocol.CapabilityChat,  // nor this: it runs chat turns read-only with their token budget (KIN-418)
		protocol.CapabilityTools, // nor this: it connects the CLI to the panel's tools (KIN-648)
		// nor this: it installs the SDKs an assignment's capabilities name (Assign.Capabilities, Assign.SDKInstall);
		// advertised also with --sdk-install=off or as root, when nothing is installable
		protocol.CapabilitySDKInstall}
	if ciWorkloads {
		kinds = append(kinds, protocol.CommandWorkloadsApply, protocol.CommandWorkloadsAction)
	}
	if selfUpdate { // KIN-232: only with --self-update (an update unit to start exists)
		kinds = append(kinds, protocol.CommandAgentUpdate)
	}
	if cliInstall { // KIN-290: unless --cli-install=off
		kinds = append(kinds, protocol.CommandCLIInstall)
	}
	return kinds
}
