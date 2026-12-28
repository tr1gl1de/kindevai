package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"testing"

	auditdomain "github.com/tr1gl1de/kindevai/internal/audit/domain"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-199): a share link created during a takeover is listed as active in the review and revoked through the
// workflow context; a revoked or unknown link, or links turned off, read as inactive; only the Owner sees links.
func TestReviewSharesTarget(t *testing.T) {
	t.Parallel()
	cp, _, _, _ := chatCP(t, t.TempDir())
	target := reviewShares{cp.wf}
	ctx := t.Context()
	if st, err := target.ReviewState(ctx, ownerP, "nope"); err != nil || st != auditdomain.ReviewInactive {
		t.Fatalf("links off: %s %v", st, err)
	}
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	wireArtifacts(cp.wf, cp.inst, artifactConfig{Limits: workflow.DefaultArtifactLimits()}, cp.channel, files, nil)
	task, err := cp.wf.CreateTask(ctx, "p1", "Research", "", "owner1")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("# Research")
	sum := sha256.Sum256(data)
	if _, err := cp.inst.DB.ExecContext(ctx, `INSERT INTO agent_artifacts(id, project_id, task_id, step_id, fence, runner_id, name,
		size, sha256, kind, content_type, created_at) VALUES ('a1', 'p1', ?, 'S1', 1, 'r', 'research.md', ?, ?, 'markdown',
		'text/markdown', '2026-12-07T00:00:00.000000000Z')`, task.ID, len(data), hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if err := wireShares(cp.wf, cp.inst, identitydb.NewUserRepository(cp.inst.DB), &workflowhttp.Handler{Service: cp.wf}, true,
		"https://cp.example.com"); err != nil {
		t.Fatal(err)
	}
	sh, _, err := cp.wf.CreateShare(ctx, ownerP, task.ID, "a1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := target.ReviewState(ctx, ownerP, sh.ID); err != nil || st != auditdomain.ReviewActive {
		t.Fatalf("new link: %s %v", st, err)
	}
	if _, err := target.ReviewState(ctx, auth.Principal{UserID: "u2", Login: "bob"}, sh.ID); err == nil {
		t.Fatal("a non-Owner read a link's state")
	}
	if err := target.Revoke(ctx, ownerP, sh.ID); err != nil {
		t.Fatal(err)
	}
	if st, err := target.ReviewState(ctx, ownerP, sh.ID); err != nil || st != auditdomain.ReviewInactive {
		t.Fatalf("revoked link: %s %v", st, err)
	}
	var n int
	if err := cp.inst.DB.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE kind = 'artifact.share_revoked'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("share_revoked events = %d %v", n, err)
	}
}
