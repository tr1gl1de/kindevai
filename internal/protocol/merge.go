package protocol

// Conflict resolution (KIN-389, KB KIN-A-20): when a task's pull request conflicts with the integration branch, the
// Control Plane reopens the step and sends its implementer an Assign with Merge set. The runner merges the integration
// branch's head into the step's work branch in the attempt's worktree (git merge, never a rebase, never a force push),
// leaves the conflicts for the AI CLI, adds both sides of the conflicted files to the prompt as untrusted data and
// reports the conflicts (WorkspacePrepared.Merge). At the attempt's end a resolved merge is committed as a merge commit;
// unresolved conflicts are dropped with the merge and reported (WorkspaceChanges.Merge). The Control Plane decides
// everything else: the limits, the scope, the review and the merge.

// CapabilityMerge is advertised in Capabilities.Commands by a runner that handles Assign.Merge. It is not a command; a
// runner that predates it is never sent a conflict resolution.
const CapabilityMerge = "execution.assign.merge"

// MaxConflicts bounds the conflicted paths a report lists (Total counts them all).
const MaxConflicts = 200

// MergeReport is WorkspacePrepared.Merge: Into is the integration branch's head merged into the work branch (also the
// attempt's BaseSHA), Conflicts the paths git could not merge by itself.
type MergeReport struct {
	Into      string         `json:"into"`
	Conflicts []ConflictFile `json:"conflicts"`
	Total     int            `json:"total"`
}

// ConflictFile is one conflicted path: Lines inside its conflict regions; Binary when it holds no text the agent could
// edit (or is too large to read).
type ConflictFile struct {
	Path   string `json:"path"`
	Lines  int    `json:"lines"`
	Binary bool   `json:"binary,omitempty"`
}

// MergeOutcome is WorkspaceChanges.Merge (a final report): Into is the merged commit when the attempt's head contains
// it; Unresolved the conflicted paths still unresolved at the end (the merge was then dropped and the branch set back).
type MergeOutcome struct {
	Into       string   `json:"into,omitempty"`
	Unresolved []string `json:"unresolved,omitempty"`
}
