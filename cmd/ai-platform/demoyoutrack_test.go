package main

import (
	"log/slog"
	"testing"
	"time"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-195: in demo mode the YouTrack write-back of a task linked to an issue is delivered to the demo's YouTrack, a
// no-op that succeeds: the write is published, nothing goes dead and no write-back alert is raised. Outside demo mode
// (no marker) the same write still fails as "not configured".
func TestDemoWriteBackSucceedsWithoutACall(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		demo       *demoInfo
		status     integrations.WriteStatus
		dead, fail int
	}{
		{"demo", &demoInfo{Version: 1, Login: demoLogin}, integrations.WritePublished, 0, 0},
		{"not demo", nil, integrations.WriteFailed, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = inst.Close() })
			logger := slog.New(slog.DiscardHandler)
			msg := newMessaging(inst, logger)
			integ := newIntegrations(inst, msg, newAudit(inst, logger), "", logger)
			if _, err := inst.DB.ExecContext(ctx,
				"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', '2026-11-25T10:00:00Z')"); err != nil {
				t.Fatal(err)
			}
			if err := integrationsdb.New(inst.DB).SetProjectYouTrack(ctx, "p1", "KIN", time.Now()); err != nil {
				t.Fatal(err) // an article is written only into its own YouTrack project (KIN-635)
			}
			wf := &workflowapp.Service{}
			wireWriteBack(wf, inst, msg, integ, "")
			wireDemoWriteBack(tc.demo, wf)
			if err := wf.IssueSync.Comment(ctx, "task/T1/v4/final", "T1", "p1", workflow.YouTrackRef("KIN-7"), "Done"); err != nil {
				t.Fatal(err)
			}
			if err := wf.IssueSync.Article(ctx, "task/T1/v4/kb", "T1", "p1", workflow.YouTrackRef("KIN-7"), "KIN-A-3", "Login", "Text"); err != nil {
				t.Fatal(err)
			}
			if _, err := msg.Outbox.Poll(ctx); err != nil {
				t.Fatal(err)
			}
			writes := integrationsdb.New(inst.DB)
			for _, key := range []string{"task/T1/v4/final", "task/T1/v4/kb"} {
				if w, err := writes.IssueWrite(ctx, key); err != nil || w.Status != tc.status {
					t.Errorf("write %s = %+v, %v, want %s", key, w, err, tc.status)
				}
			}
			if dead, err := msg.Outbox.Dead(ctx, 10); err != nil || len(dead) != tc.dead {
				t.Errorf("dead = %+v, %v, want %d", dead, err, tc.dead)
			}
			var alerts int
			if err := inst.DB.QueryRowContext(ctx, "SELECT count(*) FROM outbox_events WHERE topic = ?",
				integrationsapp.TopicYouTrackWriteFailed).Scan(&alerts); err != nil || alerts != tc.fail {
				t.Errorf("write-back failure alerts = %d, %v, want %d", alerts, err, tc.fail)
			}
		})
	}
}
