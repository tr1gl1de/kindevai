package domain

import "slices"

// Reading the project's other repositories (KIN-329, KB KIN-A-21). While the Owner's switch is on and the runner can do it,
// an attempt gets read-only copies of the repositories its work needs. Which ones is decided here from the project's
// registry and the approved plan; whether it may is checked again when the credentials are issued.

// MaxReads bounds the repositories one attempt gets (protocol.MaxReads).
const MaxReads = 20

// ReadsOf are the repositories step ps needs besides its own: those the plan says it reads, then those its other steps
// change. Both were validated against the project's repositories when the plan was stored.
func (p Plan) ReadsOf(ps PlanStep) []string {
	var out []string
	for _, r := range slices.Concat(ps.Reads, p.TouchedRepositories()) {
		if r != ps.Repository && !slices.Contains(out, r) && len(out) < MaxReads {
			out = append(out, r)
		}
	}
	return out
}

// OtherRepositories are the project's repositories besides start, the main one first: what a planner, who has to find out
// where a task belongs, may look into.
func OtherRepositories(repos []RepositoryInfo, start string) []string {
	var out []string
	for _, main := range []bool{true, false} {
		for _, r := range repos {
			if r.Main == main && r.Name != start && len(out) < MaxReads {
				out = append(out, r.Name)
			}
		}
	}
	return out
}

// readsRule tells a planner that it gets copies of the others.
const readsRule = "- Read-only copies of the other repositories are listed at the very end of this prompt, or why one is missing. Look into the " +
	"ones the task may concern instead of guessing. If a step has to look at a repository it does not change, name it in the step's " +
	"reads; the repositories other steps change are added by themselves.\n"
