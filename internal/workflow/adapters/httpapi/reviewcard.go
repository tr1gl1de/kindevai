package httpapi

import (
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
	CI         string   `json:"ci"` // passed | failed | pending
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

func reviewCardView(c *app.ReviewCard, owner bool) *ReviewCardView {
	if c == nil {
		return nil
	}
	v := &ReviewCardView{ApprovalID: c.Approval.ApprovalID, PlanRevision: c.Approval.Revision, PlanHash: c.Approval.PlanHash,
		Risk: c.Approval.Risk, Fingerprint: c.Approval.Fingerprint, CanDecide: owner,
		SensitivePaths: c.Approval.Sensitive, OutsidePlan: c.Approval.Outside, CI: string(c.CI), Pulls: make([]ReviewPullView, 0, len(c.Pulls)),
		ReworkRound: c.ReworkRound, ReworkLimit: c.ReworkLimit}
	for _, p := range c.Pulls {
		files := p.Files
		if files == nil {
			files = []string{}
		}
		v.Pulls = append(v.Pulls, ReviewPullView{Repository: p.Repository, Branch: p.Branch, Base: p.Base, Number: p.Number,
			URL: p.URL, Files: files, FilesTotal: p.FilesTotal, CI: string(p.CI), CIDetail: p.CIDetail, Merged: p.Merged})
	}
	if r := c.Reviewer; r != nil {
		v.Reviewer = &ReviewerView{Verdict: string(r.Verdict), Summary: r.Summary, Findings: r.Findings}
	}
	return v
}
