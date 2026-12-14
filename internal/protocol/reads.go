package protocol

// CapabilityReads is advertised in Capabilities.Commands by a runner that can fetch the project's other repositories for
// reading (KIN-329, KB KIN-A-18). It is not a command: it says that the runner handles Assign.Reads. A runner that predates
// it is never sent any.
const CapabilityReads = "execution.assign.reads"
