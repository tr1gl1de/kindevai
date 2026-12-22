package httpapi

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-620: the files of the review facts that could read as others are quoted.
func TestReviewCardQuotesDisguisedPaths(t *testing.T) {
	t.Parallel()
	v := reviewCardView(&app.ReviewCard{Pulls: []app.ReviewPull{{Files: []string{"au\u200dth/a.go", "b.go"}}}}, true)
	if want := []string{`"au\u200dth/a.go"`, "b.go"}; !slices.Equal(v.Pulls[0].Files, want) {
		t.Errorf("%q", v.Pulls[0].Files)
	}
}

func TestAttemptChangesQuoteDisguisedPaths(t *testing.T) {
	t.Parallel()
	v := workspaceView(app.AttemptWorkspace{Changes: &app.WorkspaceChanges{
		Files:               []app.ChangedFile{{Path: "au\ufe0fth/a.go", Status: "M"}},
		InstructionsChanged: []app.InstructionChange{{Path: "docs\u200b/CLAUDE.md"}}}})
	if v.Changes.Files[0].Path != `"au\ufe0fth/a.go"` || v.Changes.InstructionsChanged[0].Path != `"docs\u200b/CLAUDE.md"` {
		t.Errorf("%+v", v.Changes)
	}
}
