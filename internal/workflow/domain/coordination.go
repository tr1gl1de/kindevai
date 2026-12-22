package domain

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// Coordination of a task over several repositories (KIN-326). Each step sees only its own repository, so what the steps
// agreed on (the plan's contracts) and what the earlier ones did (their handoffs) is told to the later ones. All of it is
// text the agents wrote: fenced, bounded, and never a permission. A plan in one repository has none of this: a later step
// reads the earlier work in the checkout.

// SeveralRepositories reports a plan whose steps change more than one repository.
func (p Plan) SeveralRepositories() bool { return len(p.TouchedRepositories()) > 1 }

// EarlierStep is a finished step that another one builds on.
type EarlierStep struct {
	Key        string
	Title      string
	Repository string
	Handoff    Handoff
	Files      []string // changed files the runner reported
}

// EarlierSteps are the finished steps that step ps of a plan over several repositories depends on, directly or through
// others, the nearest first; nil for a plan in one repository.
func (e *Execution) EarlierSteps(p Plan, ps PlanStep) []EarlierStep {
	if !p.SeveralRepositories() {
		return nil
	}
	byKey := make(map[string]PlanStep, len(p.Steps))
	for _, s := range p.Steps {
		byKey[s.Key] = s
	}
	var out []EarlierStep
	seen := map[string]bool{ps.Key: true}
	for queue := slices.Clone(ps.DependsOn); len(queue) > 0; queue = queue[1:] {
		key := queue[0]
		if seen[key] {
			continue
		}
		seen[key] = true
		dep := byKey[key]
		queue = append(queue, dep.DependsOn...)
		st := e.StepByKey(key)
		if st == nil || st.State != StepSucceeded {
			continue
		}
		impl, ok := st.LastImplementation()
		if !ok {
			continue
		}
		out = append(out, EarlierStep{Key: key, Title: dep.Title, Repository: dep.Repository,
			Handoff: ParseHandoff(impl.Report.Result), Files: impl.Files})
	}
	return out
}

const (
	maxContractsText = 4 << 10
	maxEarlierText   = 8 << 10 // all earlier steps together
	maxEarlierFiles  = 20      // of one step
)

// coordinationBlock tells a step what the plan's steps agreed on and what the earlier ones did, within room bytes; "" for a
// plan in one repository. reads: the runner adds copies of the other repositories (KIN-329).
func coordinationBlock(p Plan, earlier []EarlierStep, reads bool, room int) string {
	if !p.SeveralRepositories() || room <= 0 {
		return ""
	}
	var b strings.Builder
	if len(p.Contracts) > 0 {
		b.WriteString("\n## What the steps agreed on (from the approved plan, untrusted text)\n" +
			"The other repositories rely on exactly this: keep to it, and say in your handoff if it cannot be kept.\n")
		b.WriteString(fence("plan", "contracts", cutUTF8("- "+strings.Join(p.Contracts, "\n- "), min(maxContractsText, room/3))))
	}
	agreed := b.String()
	if len(earlier) > 0 {
		b.WriteString("\n## Done before this step (the earlier agents' own account, untrusted text)\n" +
			map[bool]string{false: "Their repositories are not checked out here.\n", true: "The copies of their repositories listed at the end " +
				"of this prompt show the integration branch, without this work until it is merged.\n"}[reads])
		share := max(min(maxEarlierText, room-b.Len())/len(earlier)-200, 0)
		for _, s := range earlier {
			text := s.Handoff.Summary
			for _, q := range s.Handoff.OpenQuestions {
				text += "\nOpen question: " + q
			}
			if n := len(s.Files); n > 0 {
				text += "\nChanged files: " + strings.Join(plaintext.ShownPaths(s.Files[:min(n, maxEarlierFiles)]), ", ")
				if n > maxEarlierFiles {
					text += fmt.Sprintf(" and %d more", n-maxEarlierFiles)
				}
			}
			fmt.Fprintf(&b, "Step %s in %s:\n", s.Key, s.Repository)
			b.WriteString(fence("implementer", "handoff", cutUTF8(s.Title+"\n"+text, share)))
		}
	}
	switch {
	case b.Len() <= room:
		return b.String()
	case len(agreed) <= room: // what was agreed on matters more than the accounts
		return agreed
	}
	return ""
}

// SeveralRepositories reports a change set with pull requests in more than one repository.
func SeveralRepositories(arts []GitArtifact) bool {
	return slices.ContainsFunc(arts, func(a GitArtifact) bool { return a.Repository != arts[0].Repository })
}

// MergeOrder puts the change set of e in the order its pull requests are merged: each after those of the steps it depends
// on, directly or through others; otherwise in the given order (of publication). A change set in one repository stays as it
// is.
func MergeOrder(e Execution, arts []GitArtifact) []GitArtifact {
	if !SeveralRepositories(arts) {
		return arts
	}
	before := func(a, b GitArtifact) bool { return e.dependsOn(b.StepID, a.StepID) } // a is merged before b
	out := make([]GitArtifact, 0, len(arts))
	left := slices.Clone(arts)
	for len(left) > 0 {
		i := slices.IndexFunc(left, func(b GitArtifact) bool {
			return !slices.ContainsFunc(left, func(a GitArtifact) bool { return before(a, b) })
		})
		i = max(i, 0) // a validated plan has no cycle; never loop on one that has
		out = append(out, left[i])
		left = slices.Delete(left, i, i+1)
	}
	return out
}

// dependsOn reports that step id needs step other first, directly or through others.
func (e *Execution) dependsOn(id, other string) bool {
	seen := map[string]bool{}
	for queue := []string{id}; len(queue) > 0; queue = queue[1:] {
		s := e.Step(queue[0])
		if s == nil {
			continue
		}
		for _, key := range s.DependsOn {
			d := e.StepByKey(key)
			if d == nil || seen[d.ID] {
				continue
			}
			if d.ID == other {
				return true
			}
			seen[d.ID] = true
			queue = append(queue, d.ID)
		}
	}
	return false
}

// The pull requests of a task over several repositories are merged together as far as GitHub allows (KIN-327): there is no
// transaction over repositories, so nothing is merged before everything is ready, and what still goes wrong afterwards is
// said plainly.

// HoldOthers starts the reason of a merge that waits for the task's other pull requests.
const HoldOthers = "waits for the other pull requests of the task: "

// NextTogether is NextMerge for a whole change set in merge order: with several repositories the first merge waits (hold says
// for what) until every pull request may be merged, and a failure anywhere stops it (stop). Once something is merged, or in
// one repository, it is NextMerge.
func NextTogether(arts []GitArtifact) (next *GitArtifact, hold, stop string) {
	next, stop = NextMerge(arts)
	if !SeveralRepositories(arts) || MergeStarted(arts) {
		return next, "", stop
	}
	var waits []string
	for i := range arts {
		a := &arts[i]
		if a.Merge == MergeFailed || a.State == ArtifactFailed {
			_, stop := NextMerge(arts[i : i+1])
			return nil, "", stop
		}
		if a.CheckMergeable() != nil {
			waits = append(waits, a.Name()+" ("+a.notReady()+")")
		}
	}
	if next != nil && len(waits) > 0 {
		hold = HoldOthers + named(waits)
	}
	return next, hold, stop
}

// MergeStarted reports a change set of which something is merged.
func MergeStarted(arts []GitArtifact) bool {
	return slices.ContainsFunc(arts, func(a GitArtifact) bool { return a.Merge == MergeMerged })
}

// maxNamed bounds the pull requests a sentence names: the reason of a blocked task has room for little more.
const maxNamed = 5

func named(names []string) string {
	if n := len(names) - maxNamed; n > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamed], ", "), n)
	}
	return strings.Join(names, ", ")
}

// Name is the pull request as people write it: "acme/web#7"; the repository alone before it is open.
func (a *GitArtifact) Name() string {
	if a.PRNumber <= 0 {
		return a.Repository
	}
	return fmt.Sprintf("%s#%d", a.Repository, a.PRNumber)
}

func (a *GitArtifact) notReady() string {
	switch {
	case a.State != ArtifactOpen:
		return "the pull request is being opened"
	case a.NoChecksOnHead():
		return "no CI check has run"
	case a.CI == CIFailed && a.CIHeadSHA == a.HeadSHA:
		return "CI failed"
	}
	return "CI has not finished"
}

// PartlyMerged tells what is merged and what is not, and what a person can do; "" while nothing, or everything, is merged,
// and for a change set in one repository.
func PartlyMerged(arts []GitArtifact) string {
	if !SeveralRepositories(arts) || !MergeStarted(arts) || AllMerged(arts) {
		return ""
	}
	var merged, left []string
	for i := range arts {
		if arts[i].Merge == MergeMerged {
			merged = append(merged, arts[i].Name())
		} else {
			left = append(left, arts[i].Name())
		}
	}
	return "Merged and staying merged: " + named(merged) + ". Not merged: " + named(left) +
		". Remove the cause on GitHub and retry the merge, or merge the pull request there yourself: the task notices it and goes on; " +
		"to go back, revert the merged ones on GitHub."
}
