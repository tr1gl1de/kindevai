package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestImportedTextIsMadeValid(t *testing.T) {
	t.Parallel()
	if got := ImportTitle("  Fix\n the\tlogin \x00\u202e page ", "KIN-1"); got != "Fix the login page" {
		t.Errorf("title = %q", got)
	}
	if got := ImportTitle(" \n ", "KIN-1"); got != "KIN-1" {
		t.Errorf("empty title = %q", got)
	}
	if got := []rune(ImportTitle(strings.Repeat("я", 300), "KIN-1")); len(got) != MaxTitleLen || got[len(got)-1] != '…' {
		t.Errorf("long title has %d runes", len(got))
	}
	got, cut := ImportText("a\r\nb\x07\tc\xff", MaxDescriptionBytes)
	if got != "a\nb\tc" || cut {
		t.Errorf("text = %q, %v", got, cut)
	}
	long, cut := ImportText(strings.Repeat("я", MaxDescriptionBytes), MaxDescriptionBytes)
	if !cut || len(long) > MaxDescriptionBytes || !strings.HasSuffix(long, ImportCutNote) {
		t.Errorf("long text: %d bytes, cut %v", len(long), cut)
	}
	i, err := NewIssue("i1", "p1", 1, "c1", "i", IssueInput{Title: ImportTitle("x", "K-1"), Description: long}, "u1", time.Now())
	if err != nil || i.Title != "x" {
		t.Errorf("an imported card is refused: %v", err)
	}
}

func TestImportedCommentNamesAuthorAndDateAsText(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC)
	c, cut := NewImportedComment("m1", "i1", "Jane *Doe*\n# admin", at, "Looks good")
	if cut || c.Validate() != nil || c.AuthorKind != AuthorSystem || c.AuthorID != ImportAuthorID || !c.CreatedAt.Equal(at) {
		t.Fatalf("comment = %+v, cut %v", c, cut)
	}
	if c.Body != "> YouTrack · Jane \\*Doe\\* \\# admin · 2026-03-04 05:06 UTC\n\nLooks good" {
		t.Errorf("body = %q", c.Body)
	}
	if c, cut := NewImportedComment("m1", "i1", strings.Repeat("a", 500), at, strings.Repeat("b", MaxCommentBytes)); !cut || c.Validate() != nil {
		t.Errorf("a long comment is refused: %v, cut %v", c.Validate(), cut)
	}
	if !c.Imported() || (Comment{AuthorKind: AuthorSystem}).Imported() {
		t.Error("Imported() does not tell imported comments apart")
	}
}

func TestImportedFieldsMap(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]Priority{"Show-stopper": PriorityCritical, "Critical": PriorityCritical,
		"Критический": PriorityCritical, "Major": PriorityHigh, "Высокий": PriorityHigh, "Normal": PriorityNormal,
		"": PriorityNormal, "whatever": PriorityNormal, "Minor": PriorityLow, "Низкий": PriorityLow} {
		if got := ImportPriority(name); got != want {
			t.Errorf("ImportPriority(%q) = %s, want %s", name, got, want)
		}
	}
	for name, want := range map[string]Category{"Backlog": CategoryBacklog, "Open": CategoryTodo, "To do": CategoryTodo,
		"In Progress": CategoryInProgress, "Develop": CategoryInProgress, "В работе": CategoryInProgress,
		"In Review": CategoryReview, "To Verify": CategoryReview, "Test": CategoryReview, "Blocked": CategoryBlocked,
		"On hold": CategoryBlocked, "Done": CategoryDone, "Fixed": CategoryDone, "": CategoryBacklog, "Marketing": CategoryBacklog} {
		if got := SuggestCategory(name); got != want {
			t.Errorf("SuggestCategory(%q) = %s, want %s", name, got, want)
		}
	}
	for _, c := range []struct {
		l    SourceLink
		want string
	}{
		{SourceLink{Outward: true, Type: "Depend", SourceToTarget: "is required for", TargetToSource: "depends on"}, "blocks"},
		{SourceLink{Type: "Depend", SourceToTarget: "is required for", TargetToSource: "depends on"}, "blocked_by"},
		{SourceLink{Outward: true, Type: "Blocking", SourceToTarget: "is blocked by", TargetToSource: "blocks"}, "blocked_by"},
		{SourceLink{Type: "Blocking", SourceToTarget: "blocks", TargetToSource: "is blocked by"}, "blocked_by"},
		{SourceLink{Outward: true, Type: "Subtask", SourceToTarget: "parent for", TargetToSource: "subtask of"}, "parent"},
		{SourceLink{Type: "Subtask", SourceToTarget: "parent for", TargetToSource: "subtask of"}, "subtask"},
		// The type's name counts, not its wording: that may be in the language of the instance.
		{SourceLink{Outward: true, Type: "Subtask", SourceToTarget: "родитель для", TargetToSource: "подзадача"}, "parent"},
		{SourceLink{Type: "Depend", SourceToTarget: "требуется для", TargetToSource: "зависит от"}, "blocked_by"},
		{SourceLink{Type: "Relates", SourceToTarget: "relates to"}, "relates"},
	} {
		if got := c.l.Kind(); got != c.want {
			t.Errorf("%+v = %s, want %s", c.l, got, c.want)
		}
	}
}

func TestImportLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := NewImport("im1", "p1", ImportProject{Key: "KIN", Instance: "https://yt.example"}, "u1", now)
	if !i.Active() || i.State != ImportPreviewing || i.Step != 1 {
		t.Fatalf("new import = %+v", i)
	}
	if err := i.Start(nil, now); !errors.Is(err, ErrImportNotReady) {
		t.Fatalf("start while previewing = %v", err)
	}
	i.Next(ImportReady, now)
	if i.Active() || i.Step != 2 {
		t.Fatalf("ready = %+v", i)
	}
	if err := i.Start(map[string]string{"Open": "c1"}, now); err != nil || i.State != ImportImporting || i.Step != 3 {
		t.Fatalf("start = %v, %+v", err, i)
	}
	i.Fail("source_unavailable", now)
	if i.Active() || i.State != ImportFailed || i.ErrorCode == "" || i.FinishedAt == nil {
		t.Fatalf("failed = %+v", i)
	}
	if err := i.Start(nil, now); err != nil || i.State != ImportImporting || i.ErrorCode != "" || i.FinishedAt != nil ||
		i.StateColumns["Open"] != "c1" {
		t.Fatalf("continue = %v, %+v", err, i)
	}
	i.Next(ImportLinking, now)
	i.Fail("source_unavailable", now)
	if err := i.Start(nil, now); err != nil || i.State != ImportLinking {
		t.Fatalf("continue linking = %v, %+v", err, i)
	}
	i.Next(ImportCompleted, now)
	if i.Active() || i.FinishedAt == nil {
		t.Fatalf("completed = %+v", i)
	}
	if err := i.Cancel(now); !errors.Is(err, ErrImportNotRunning) {
		t.Fatalf("cancel a finished import = %v", err)
	}
	p := NewImport("im2", "p1", ImportProject{Key: "KIN"}, "u1", now)
	p.Fail("source_refused", now)
	if err := p.Start(nil, now); !errors.Is(err, ErrImportNotReady) {
		t.Fatalf("start after a failed preview = %v", err)
	}
}
