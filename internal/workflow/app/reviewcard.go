package app

import (
	"context"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The review card of the task chat (KIN-516): while the merge into dev waits for the Owner's approval and the task is
// VERIFYING, the chat shows the pull request(s), the changed files, CI, the independent reviewer's verdict and the
// rework budget. It is computed from what publishing, CI and the review already stored; no handler calls GitHub.

// PendingMerge is the Owner's pending integrate_dev approval of a task's current plan revision.
type PendingMerge struct {
	ApprovalID string
	Revision   int
	PlanHash   string
	Risk       string // the merge's effective risk
	// Fingerprint identifies the changes the card shows; Merge sends it back and a changed diff is refused as stale.
	Fingerprint string
	Sensitive   []string // sensitive paths the project's policy found in the changes
	Outside     []string // changed files outside the plan's scope
}

// MergeReviewReader is the approvals context's answer to "which merge waits for the Owner"; an IntegrateGate may
// implement it (the card is absent without it).
type MergeReviewReader interface {
	PendingMerge(ctx context.Context, taskID string) (PendingMerge, bool, error)
}

// CIWaived is the card's state of a head without any check run whose CI was waived (KIN-113, KIN-291): it may be
// merged, and nothing claims that CI passed. It is never stored: the artifact keeps "pending" and the waived head.
const CIWaived domain.CIState = "waived"

// ReviewPull is one pull request of the task's change set.
type ReviewPull struct {
	Repository string
	Branch     string
	Base       string
	Number     int
	URL        string // http(s) only
	Files      []string
	FilesTotal int
	CI         domain.CIState // "" before the first result counts as pending
	CIDetail   string
	Merged     bool
}

// ReviewerVerdict is the independent reviewer's latest verdict over the change set.
type ReviewerVerdict struct {
	Verdict  domain.Verdict
	Summary  string
	Findings int
}

// ReviewCard is what the owner decides on: Merge (the pending approval) or Rework.
type ReviewCard struct {
	Approval    PendingMerge
	Pulls       []ReviewPull
	CI          domain.CIState // the worst of the pulls: failed, then pending, then waived, then passed
	Reviewer    *ReviewerVerdict
	ReworkRound int // rounds used (the most of the steps)
	ReworkLimit int
}

func (s *Service) reviewCard(ctx context.Context, t domain.Task) (*ReviewCard, error) {
	r, ok := s.Integrate.(MergeReviewReader)
	if !ok || t.State != domain.TaskVerifying || s.ChangeSets == nil {
		return nil, nil
	}
	pm, ok, err := r.PendingMerge(ctx, t.ID)
	if err != nil || !ok {
		return nil, err
	}
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if !currentRun(e, t) {
		return nil, nil
	}
	all, err := s.ChangeSets.TaskArtifacts(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	card := &ReviewCard{Approval: pm, CI: domain.CIPassed, ReworkLimit: domain.MaxReworkRounds}
	for _, a := range domain.MergeOrder(e, filterRun(all, e.ID)) {
		p := ReviewPull{Repository: a.Repository, Branch: a.Branch, Base: a.PRBase, Number: a.PRNumber, URL: safeURL(a.PRURL),
			CI: pullCI(a), CIDetail: a.CIDetail, Merged: a.Merge == domain.MergeMerged}
		if st := e.Step(a.StepID); st != nil {
			if at, ok := st.LastImplementation(); ok {
				p.Files, p.FilesTotal = at.Files, max(at.FilesTotal, len(at.Files))
			}
			card.ReworkRound = max(card.ReworkRound, st.ReworkRound)
			if _, rv, ok := st.LastReview(); ok {
				card.Reviewer = mergeVerdict(card.Reviewer, rv)
			}
		}
		card.CI = worseCI(card.CI, p.CI)
		card.Pulls = append(card.Pulls, p)
	}
	if len(card.Pulls) == 0 {
		return nil, nil
	}
	return card, nil
}

func filterRun(all []domain.GitArtifact, executionID string) []domain.GitArtifact {
	var out []domain.GitArtifact
	for _, a := range all {
		if a.ExecutionID == executionID {
			out = append(out, a)
		}
	}
	return out
}

func pullCI(a domain.GitArtifact) domain.CIState {
	switch {
	case a.CIPassedOnHead():
		return domain.CIPassed
	case a.CIWaivedOnHead():
		return CIWaived
	case a.CI == domain.CIFailed && a.CIHeadSHA == a.HeadSHA:
		return domain.CIFailed
	}
	return domain.CIPending
}

func worseCI(a, b domain.CIState) domain.CIState {
	rank := map[domain.CIState]int{domain.CIPassed: 0, CIWaived: 1, domain.CIPending: 2, domain.CIFailed: 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// mergeVerdict folds the verdicts of several steps: a request for changes wins; findings add up.
func mergeVerdict(cur *ReviewerVerdict, r domain.Review) *ReviewerVerdict {
	if cur == nil {
		return &ReviewerVerdict{Verdict: r.Verdict, Summary: r.Summary, Findings: len(r.Findings)}
	}
	cur.Findings += len(r.Findings)
	if r.Verdict != domain.VerdictApprove && cur.Verdict == domain.VerdictApprove {
		cur.Verdict, cur.Summary = r.Verdict, r.Summary
	}
	return cur
}

func safeURL(u string) string {
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		return u
	}
	return ""
}
