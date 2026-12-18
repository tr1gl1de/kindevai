package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func TestTaskChat_ReviewCardView(t *testing.T) {
	t.Parallel()
	if reviewCardView(nil, true) != nil {
		t.Fatal("a card without a pending merge")
	}
	c := &app.ReviewCard{Approval: app.PendingMerge{ApprovalID: "ap1", Revision: 2, PlanHash: strings.Repeat("a", 64), Risk: "L2", Fingerprint: "fp1", Sensitive: []string{"db/x.sql"}, Outside: []string{"README.md"}},
		Pulls: []app.ReviewPull{{Repository: "o/api", Branch: "feature/x", Base: "dev", Number: 7, URL: "https://x/7",
			FilesTotal: 3, CI: domain.CIFailed, CIDetail: "test"}},
		CI: domain.CIFailed, Reviewer: &app.ReviewerVerdict{Verdict: domain.VerdictApprove, Summary: "ok", Findings: 1},
		ReworkRound: 1, ReworkLimit: 3}
	b, err := json.Marshal(reviewCardView(c, false))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"approvalId":"ap1"`, `"canDecide":false`, `"fingerprint":"fp1"`, `"sensitivePaths":["db/x.sql"]`, `"outsidePlan":["README.md"]`, `"files":[]`, `"ci":"failed"`, `"verdict":"approve"`,
		`"reworkLimit":3`, `"url":"https://x/7"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
	if v := reviewCardView(c, true); !v.CanDecide {
		t.Fatal("the Owner decides")
	}
}
