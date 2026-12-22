package httpapi

import (
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-516: the review card of the task chat — shown while the merge into dev waits for the Owner.

// ReviewPullView is one pull request of the task's change set. url is http(s) only: open it with rel="noopener".
type ReviewPullView struct {
	Repository string   `json:"repository"`
	Branch     string   `json:"branch"`
	Base       string   `json:"base,omitempty"`
	Number     int      `json:"number"`
	URL        string   `json:"url,omitempty"`
	Files      []string `json:"files"`
	FilesTotal int      `json:"filesTotal"`
	CI         string   `json:"ci"` // passed | failed | pending | waived (no CI, merge allowed)
	CIDetail   string   `json:"ciDetail,omitempty"`
	Merged     bool     `json:"merged"`
}

// ReviewerView is the independent reviewer's verdict: approve | changes_requested.
type ReviewerView struct {
	Verdict  string `json:"verdict"`
	Summary  string `json:"summary"`
	Findings int    `json:"findings"`
}

// ReviewCardView is TaskChatView.review (null when no merge waits for the Owner). Merge is the pending integrate_dev
// approval (POST /api/approvals/{approvalId}/approve with the planRevision and planHash), Rework is
// POST /api/tasks/{id}/review/rework with the same two and a required comment; canDecide is false for everyone but the
// Owner. sensitivePaths and outsidePlan are present when the changes have any.
type ReviewCardView struct {
	ApprovalID     string           `json:"approvalId"`
	PlanRevision   int              `json:"planRevision"`
	PlanHash       string           `json:"planHash"`
	Risk           string           `json:"risk"`
	Fingerprint    string           `json:"fingerprint"` // send as `reviewed` with the approve
	CanDecide      bool             `json:"canDecide"`
	CI             string           `json:"ci"`
	Pulls          []ReviewPullView `json:"pulls"`
	Reviewer       *ReviewerView    `json:"reviewer"`
	ReworkRound    int              `json:"reworkRound"`
	ReworkLimit    int              `json:"reworkLimit"`
	SensitivePaths []string         `json:"sensitivePaths,omitempty"`
	OutsidePlan    []string         `json:"outsidePlan,omitempty"`
}

// reviewCardView is the card for a reader: the Owner decides, so only they get the approval's id, hash and fingerprint,
// the file and path names, the CI text and the reviewer's words. Anyone else who sees the task gets the summary
// (pull request, counts, CI state, verdict) and nothing they could use to decide.
func reviewCardView(c *app.ReviewCard, owner bool) *ReviewCardView {
	if c == nil {
		return nil
	}
	v := &ReviewCardView{PlanRevision: c.Approval.Revision, Risk: c.Approval.Risk, CanDecide: owner, CI: string(c.CI),
		Pulls: make([]ReviewPullView, 0, len(c.Pulls)), ReworkRound: c.ReworkRound, ReworkLimit: c.ReworkLimit}
	if owner {
		v.ApprovalID, v.PlanHash, v.Fingerprint = c.Approval.ApprovalID, c.Approval.PlanHash, c.Approval.Fingerprint
		v.SensitivePaths, v.OutsidePlan = c.Approval.Sensitive, c.Approval.Outside
	}
	for _, p := range c.Pulls {
		pv := ReviewPullView{Repository: p.Repository, Branch: p.Branch, Base: p.Base, Number: p.Number, URL: p.URL,
			Files: []string{}, FilesTotal: max(p.FilesTotal, len(p.Files)), CI: string(p.CI), Merged: p.Merged}
		if owner {
			pv.Files, pv.CIDetail = plaintext.ShownPaths(p.Files), p.CIDetail
		}
		v.Pulls = append(v.Pulls, pv)
	}
	if r := c.Reviewer; r != nil {
		v.Reviewer = &ReviewerView{Verdict: string(r.Verdict), Findings: r.Findings}
		if owner {
			v.Reviewer.Summary = r.Summary
		}
	}
	return v
}
