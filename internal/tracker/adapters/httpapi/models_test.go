package httpapi

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

var (
	at   = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	est  = 120
	edit = at.Add(time.Hour)
)

func sampleColumns() []ColumnView {
	return []ColumnView{
		{ID: "c-todo", Name: "To do", Position: 0, Category: "todo", Count: 1},
		{ID: "c-doing", Name: "In progress", Position: 1, Category: "in_progress", WIPLimit: 3, Count: 1},
		{ID: "c-done", Name: "Done", Position: 2, Category: "done", Count: 0},
	}
}

func sampleCard() IssueCardView {
	return IssueCardView{ID: "i-2", Key: "DEMO-2", Number: 2, ColumnID: "c-doing", Rank: "i", Title: "Add login page",
		Priority: "high", Assignee: "agent", AssigneeName: "Kindevai agent", LabelIDs: []string{"l-ui"},
		EstimateMinutes: &est, BlockedNote: "waiting for the design", BlockedBy: []string{"DEMO-1"},
		Task: &IssueTaskView{ID: "t-9", State: "BLOCKED", BlockReason: "runner"}, UpdatedAt: at, Version: 4}
}

func boardCard() IssueCardView {
	c := sampleCard()
	c.Blocks = []string{"DEMO-5"}
	c.Relations = &RelationsView{BlockedBy: 1, Blocks: 1, Subtasks: &SubtasksView{Done: 1, Total: 2}, Parent: true}
	c.Blockers = []CardBlockerView{{Kind: "runner_offline", Since: at, Who: BlockerWhoView{Kind: "owner"}, Action: "start_runner"},
		{Kind: "dependency", Since: at, Who: BlockerWhoView{Kind: "user", ID: "u1", Label: "max"}, Action: "finish_issue",
			BlockedBy: "DEMO-1"}}
	return c
}

// The wire models of the tracker API (RFC KB KIN-A-34 §7). The golden files are also read by
// web/src/api/tracker.contract.test.ts, which checks them against the TypeScript types: change both together.
func TestWireModelsGolden(t *testing.T) {
	t.Parallel()
	plain := sampleCard()
	plain.ID, plain.Key, plain.Number, plain.ColumnID, plain.Rank, plain.Title = "i-1", "DEMO-1", 1, "c-todo", "a", "Design"
	plain.Priority, plain.Assignee, plain.AssigneeName, plain.LabelIDs = "normal", "", "", []string{}
	plain.EstimateMinutes, plain.BlockedNote, plain.BlockedBy, plain.Task = nil, "", nil, nil
	title, desc, prio, assignee, note := "Add login", "## Goal", "critical", "user:u1", ""
	labels := []string{"l-ui"}
	for name, v := range map[string]any{
		"issue_ref": IssueRefView{Provider: "local", Key: "DEMO-2", Href: "/issues/DEMO-2"},
		"board": BoardView{ProjectID: "p1", Provider: "local", Version: 7, Columns: sampleColumns(),
			Issues: []IssueCardView{plain, boardCard()}, Labels: []LabelView{{ID: "l-ui", Name: "ui", Color: "#3b82f6"}},
			DoneTruncated: true},
		"board_archive": BoardView{ProjectID: "p1", Provider: "youtrack", Version: 8, Columns: []ColumnView{}, Issues: []IssueCardView{},
			Labels: []LabelView{}, YouTrackProject: &LinkedProjectView{Key: "SHOP", Href: "https://youtrack.example/issues/SHOP"}},
		"issue": IssueView{IssueCardView: sampleCard(), ProjectID: "p1", Description: "## Goal\nA login page.",
			CreatedBy: "u1", CreatedByName: "Max", CreatedAt: at, CanRun: true, CanManage: true, RunVersion: "3f2a9c1e7b4d5a60", Provider: "local",
			YouTrackProject: &LinkedProjectView{Key: "SHOP", Href: "https://youtrack.example/issues/SHOP"},
			Source:          &IssueRefView{Provider: "youtrack", Key: "SHOP-12", Href: "https://youtrack.example/issue/SHOP-12"}, Links: []LinkView{
				{Kind: "blocked_by", Issue: LinkedIssueView{ID: "i-1", Key: "DEMO-1", Title: "Design", Done: false}},
				{Kind: "relates", Issue: LinkedIssueView{ID: "i-3", Key: "DEMO-3", Title: "Docs", Done: true}},
				{Kind: "subtask", Issue: LinkedIssueView{ID: "i-4", Key: "DEMO-4", Title: "Accounts", Done: false}},
				{Kind: "parent", Issue: LinkedIssueView{ID: "i-5", Key: "DEMO-5", Title: "Form", Done: true}},
			}},
		"comments": []CommentView{
			{ID: "m1", AuthorKind: "user", AuthorID: "u1", AuthorName: "Max", Body: "Please add SSO.", CreatedAt: at,
				EditedAt: &edit},
			{ID: "m2", AuthorKind: "agent", TaskID: "t-9", Body: "Plan is ready.", CreatedAt: at},
			{ID: "m3", AuthorKind: "system", Body: "", CreatedAt: at, Deleted: true},
		},
		"history": []IssueEventView{{At: at, Actor: "user:u1", Field: "column", Old: "c-todo", New: "c-doing",
			ActorName: "Max", OldText: "To do", NewText: "In progress"}},
		"issue_runs": []IssueRunView{
			{TaskID: "t-9", State: "BLOCKED", BlockReason: "runner", Current: true, StartedAt: &edit, StartedBy: "u1",
				StartedByName: "Max"},
			{TaskID: "t-3", State: "COMPLETED"},
		},
		"settings": TrackerSettingsView{ProjectID: "p1", Provider: "local", Key: "DEMO", KeyLocked: true,
			Version: 7, AutoRunColumnID: "c-doing", StateMap: map[string]string{"VERIFYING": "in_progress"},
			DefaultStateMap: map[string]string{"VERIFYING": "review"}, Columns: sampleColumns()},
		"create_issue": CreateIssueRequest{Title: "Add login", Description: "## Goal", ColumnID: "c-todo",
			Priority: "high", Assignee: "agent", LabelIDs: []string{"l-ui"}, EstimateMinutes: &est},
		"patch_issue": PatchIssueRequest{Version: 4, Title: &title, Description: &desc, Priority: &prio,
			Assignee: &assignee, LabelIDs: &labels, EstimateMinutes: &est, BlockedNote: &note},
		"move_issue":   MoveIssueRequest{ColumnID: "c-done", AfterID: "i-1", BeforeID: "i-3", Version: 4, CancelTask: true},
		"run_issue":    RunIssueRequest{Force: true, Version: "3f2a9c1e7b4d5a60"},
		"run_response": RunIssueResponse{TaskID: "t-9"},
		"add_link":     AddLinkRequest{Kind: "blocked_by", IssueKey: "DEMO-1"},
		"comment":      CommentRequest{Body: "LGTM"},
		"settings_request": TrackerSettingsRequest{Version: 7, Provider: "local", Key: "DEMO",
			AutoRunColumnID: "c-doing", StateMap: map[string]string{"VERIFYING": "review"}, Columns: []ColumnRequest{
				{ID: "c-todo", Name: "To do", Category: "todo"}, {Name: "QA", Category: "review", WIPLimit: 2}}},
		"import": ImportStatusView{Available: true, SourceProject: "SHOP", Import: &ImportView{ID: "im1", State: "failed",
			SourceProject: "SHOP", CanContinue: true, Error: "source_unavailable", Truncated: true,
			Counts: ImportCountsView{Found: 15, Pending: 5, Imported: 4, Existing: 3, Deleted: 2, Skipped: 1, Attachments: 6,
				Comments: 7, CommentsSkipped: 8, LabelsSkipped: 9, TextsCut: 10, Links: 11, LinksSkipped: 12},
			States:    []ImportStateView{{Name: "Open", Count: 9, ColumnID: "c-todo"}},
			Skipped:   []ImportSkippedView{{Key: "SHOP-4", Reason: "restricted"}},
			CreatedAt: at, FinishedAt: &edit}},
		"import_start": StartImportRequest{ImportID: "im1", StateColumns: map[string]string{"Open": "c-todo"}},
		"blockers":     sampleBlockers(),
		"label":        LabelRequest{Name: "ui", Color: "#3b82f6"},
		"card_attachments": CardAttachmentsView{CanUpload: true, Limits: CardAttachmentLimitsView{MaxFileBytes: 20 << 20,
			MaxCardBytes: 50 << 20, MaxCardFiles: 10}, Attachments: []CardAttachmentView{
			{ID: "f1", Name: "shot.png", Size: 2048, ContentType: "image/png", Kind: "image", CreatedAt: at,
				UploadedBy: "u1", UploaderName: "Max", CanDelete: true},
			{ID: "f2", Name: "spec.pdf", Size: 4096, ContentType: "application/pdf", Kind: "document", CreatedAt: at,
				UploadedBy: "u2", PurgedAt: &edit, PurgeReason: "card_done"},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", name+".golden.json")
			if *updateGolden {
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("wire format changed:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func sampleBlockers() BlockersView {
	retry := at.Add(time.Hour)
	owner := app.BlockerWho{Kind: app.WhoOwner}
	return blockersView(app.BlockerList{GeneratedAt: at, Truncated: true,
		Summary: app.BlockerSummary{Total: 3, Mine: 1, ByKind: map[app.BlockerKind]int{"dependency": 1, "cli_limit": 1, "approval_plan": 1},
			ByWho: map[string]int{"owner": 1, "user": 1, "system": 1}},
		Blockers: []app.Blocker{
			{WorkBlocker: app.WorkBlocker{ID: "dependency/i-2/i-1", Kind: app.BlockerDependency, ProjectID: "p1",
				IssueProvider: "local", IssueKey: "DEMO-2", Since: at}, ProjectName: "Demo", Title: "Add login page", Priority: "high",
				Who: app.BlockerWho{Kind: app.WhoUser, ID: "u1", Label: "max"}, Action: app.ActionFinishIssue, Href: "/issues/DEMO-1",
				BlockedBy: &app.BlockerIssue{Key: "DEMO-1", Title: "Design"}, Chain: []string{"DEMO-1", "DEMO-3"}, ChainLength: 2,
				Root:   &app.BlockerRoot{BlockerIssue: app.BlockerIssue{Key: "DEMO-3", Title: "Docs"}, Who: owner, Kind: "approval_plan"},
				Impact: 2, Actionable: true, Mine: true},
			{WorkBlocker: app.WorkBlocker{ID: "cli_limit/t-9", Kind: "cli_limit", ProjectID: "p2", IssueProvider: "youtrack",
				IssueKey: "LEG-7", TaskID: "t-9", TaskState: "BLOCKED", StepKey: "api", StepTitle: "API", Since: at, RetryAt: &retry,
				Detail: "usage limit", Agent: "codex", RunnerID: "r1"}, ProjectName: "Legacy", Title: "Billing",
				Who: app.BlockerWho{Kind: app.WhoSystem}, Action: app.ActionWait, Href: "/agents", Impact: 1},
			{WorkBlocker: app.WorkBlocker{ID: "approval_plan/t-8/a-1", Kind: "approval_plan", ProjectID: "p2", TaskID: "t-8",
				TaskState: "AWAITING_APPROVAL", Since: at}, ProjectName: "Legacy", Title: "Manual task", Who: owner,
				Action: app.ActionApprovePlan, Href: "/approvals/a-1", Impact: 1},
		}})
}
