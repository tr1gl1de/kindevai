package protocol

// CapabilityReads is advertised in Capabilities.Commands by a runner that can fetch the project's other repositories for
// reading (KIN-329, KB KIN-A-18). It is not a command: it says that the runner handles Assign.Reads. A runner that predates
// it is never sent any.
const CapabilityReads = "execution.assign.reads"

// CommandReadsForget tells a runner that keeps what it downloaded for reading (KIN-345) to delete it: the Owner turned the
// project's switch off, or removed the repository from the project. Body: ReadsForget. It is housekeeping only: what an attempt
// may read is decided whenever an assignment is sent.
const CommandReadsForget = "reads.forget"

// ReadsForget is the body of reads.forget; Repository ("owner/name") empty means all of the project's.
type ReadsForget struct {
	Project    string `json:"project"`
	Repository string `json:"repository,omitempty"`
}

// MaxReads bounds Assign.Reads.
const MaxReads = 20

// RepositoryRead is another repository of the assignment's project that the attempt's agent may read (Assign.Reads). Base
// and Credential are added by the Control Plane right before sending, after it checked the project's switch and registry
// again; the command log never holds them. The credential can read the contents of this one repository only.
type RepositoryRead struct {
	Repository string         `json:"repository"` // "owner/name"
	Base       string         `json:"base,omitempty"`
	Credential *GitCredential `json:"credential,omitempty"`
	// Missing is why the Control Plane gives no access to it (ReadMissing*): the agent is told that it is not there.
	Missing string `json:"missing,omitempty"`
}

// Why a repository the plan needs for reading is not there. The attempt runs without it.
const (
	ReadMissingNotInProject = "not_in_project" // not registered in this project (any more)
	ReadMissingOff          = "off"            // the Owner turned reading other repositories off
	ReadMissingNoAccess     = "no_access"      // the Control Plane got no credential for it
	ReadMissingFetch        = "fetch_failed"   // git could not fetch it
	ReadMissingTooLarge     = "too_large"      // over the runner's limits
	ReadMissingNoSpace      = "no_space"       // not enough free disk on the runner
	ReadMissingTimeout      = "timeout"
	ReadMissingFailed       = "failed" // anything else
)

// ReadReport is one repository of WorkspacePrepared.Reads: the commit whose files the agent got, or why it got none.
// LeftOut counts the entries the copy does not hold: links, submodules and files an AI CLI would take as instructions.
type ReadReport struct {
	Repository string `json:"repository"`
	Branch     string `json:"branch,omitempty"`
	SHA        string `json:"sha,omitempty"`
	LeftOut    int    `json:"leftOut,omitempty"`
	Missing    string `json:"missing,omitempty"`
}
