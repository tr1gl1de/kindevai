package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func field(err error) string {
	var v *ValidationError
	if errors.As(err, &v) {
		return v.Field + ":" + v.Code
	}
	return ""
}

func TestParseKey(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"KIN", "AB", "A1", "ABCDEFGHIJ", "X9Y"} {
		if k, err := ParseKey(ok); err != nil || string(k) != ok {
			t.Errorf("ParseKey(%q) = %q, %v", ok, k, err)
		}
	}
	for _, bad := range []string{"", "A", "kin", "1AB", "AB-C", "ABCDEFGHIJK", "AB_C", "ÄB"} {
		if _, err := ParseKey(bad); field(err) != "key:key_format" {
			t.Errorf("ParseKey(%q) err = %v, want key:key_format", bad, err)
		}
	}
}

func TestKeyFromSlug(t *testing.T) {
	t.Parallel()
	for slug, want := range map[string]Key{"kin": "KIN", "my-app": "MYAPP", "42-very-long-slug": "P42VERYLON", "a1": "A1"} {
		if got := KeyFromSlug(slug); got != want {
			t.Errorf("KeyFromSlug(%q) = %q, want %q", slug, got, want)
		}
		if _, err := ParseKey(string(KeyFromSlug(slug))); err != nil {
			t.Errorf("KeyFromSlug(%q) is not a valid key: %v", slug, err)
		}
	}
}

func TestIssueKeyRoundTrip(t *testing.T) {
	t.Parallel()
	k, err := ParseIssueKey("DEMO-42")
	if err != nil || k.Key != "DEMO" || k.Number != 42 || k.String() != "DEMO-42" {
		t.Fatalf("ParseIssueKey = %+v, %v", k, err)
	}
	for _, bad := range []string{"DEMO", "DEMO-0", "DEMO-01", "demo-1", "DEMO--1", "D-1", "DEMO-12345678901"} {
		if _, err := ParseIssueKey(bad); err == nil {
			t.Errorf("ParseIssueKey(%q) accepted", bad)
		}
	}
}

func validIssue() Issue {
	return Issue{ID: "i1", ProjectID: "p1", Number: 1, ColumnID: "c1", Rank: "i", Title: "Add login",
		Priority: PriorityNormal, CreatedAt: now, UpdatedAt: now}
}

func TestIssueValidate(t *testing.T) {
	t.Parallel()
	if err := validIssue().Validate(); err != nil {
		t.Fatalf("valid issue: %v", err)
	}
	est := 90
	full := validIssue()
	full.Description, full.Assignee, full.EstimateMinutes = strings.Repeat("я", MaxDescriptionBytes/2), "user:u1", &est
	full.Labels, full.BlockedNote, full.Priority = []string{"l1", "l2"}, "waiting for design", PriorityCritical
	full.Title = strings.Repeat("т", MaxTitleLen)
	if err := full.Validate(); err != nil {
		t.Fatalf("issue at the limits: %v", err)
	}
	neg := -1
	labels := make([]string, MaxLabels+1)
	for i := range labels {
		labels[i] = "l" + strings.Repeat("x", i)
	}
	for name, c := range map[string]struct {
		mut  func(*Issue)
		want string
	}{
		"empty title":       {func(i *Issue) { i.Title = "  " }, "title:title_format"},
		"long title":        {func(i *Issue) { i.Title = strings.Repeat("a", MaxTitleLen+1) }, "title:title_format"},
		"multiline title":   {func(i *Issue) { i.Title = "a\nb" }, "title:title_format"},
		"long description":  {func(i *Issue) { i.Description = strings.Repeat("a", MaxDescriptionBytes+1) }, "description:description_too_long"},
		"control chars":     {func(i *Issue) { i.Description = "a\x00b" }, "description:description_format"},
		"too many labels":   {func(i *Issue) { i.Labels = labels }, "labels:too_many_labels"},
		"duplicate label":   {func(i *Issue) { i.Labels = []string{"l1", "l1"} }, "labels:duplicate_label"},
		"bad priority":      {func(i *Issue) { i.Priority = "urgent" }, "priority:priority"},
		"bad assignee":      {func(i *Issue) { i.Assignee = "bob" }, "assignee:assignee"},
		"empty user":        {func(i *Issue) { i.Assignee = "user:" }, "assignee:assignee"},
		"negative estimate": {func(i *Issue) { i.EstimateMinutes = &neg }, "estimateMinutes:estimate"},
		"bad rank":          {func(i *Issue) { i.Rank = "a0" }, "rank:rank"},
		"no column":         {func(i *Issue) { i.ColumnID = "" }, "columnId:column_required"},
		"zero number":       {func(i *Issue) { i.Number = 0 }, "number:number"},
		"long blocked note": {func(i *Issue) { i.BlockedNote = strings.Repeat("a", MaxBlockedNoteLen+1) }, "blockedNote:blocked_note_format"},
	} {
		i := validIssue()
		c.mut(&i)
		if got := field(i.Validate()); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestNewIssueNormalises(t *testing.T) {
	t.Parallel()
	i, err := NewIssue("i1", "p1", 3, "c1", "i", IssueInput{Title: "  Fix bug  "}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	if i.Title != "Fix bug" || i.Priority != PriorityNormal || i.Version != 0 || i.CreatedBy != "u1" {
		t.Fatalf("NewIssue = %+v", i)
	}
}

func TestPriorityOrder(t *testing.T) {
	t.Parallel()
	// decision §12-4: queued work starts by priority, then FIFO
	if PriorityCritical.Order() >= PriorityHigh.Order() || PriorityHigh.Order() >= PriorityNormal.Order() ||
		PriorityNormal.Order() >= PriorityLow.Order() {
		t.Fatal("priority order is not critical < high < normal < low")
	}
	if Priority("").Order() != PriorityNormal.Order() {
		t.Fatal("no priority (task without a card) must queue as normal")
	}
}

func TestAssignee(t *testing.T) {
	t.Parallel()
	if a := UserAssignee("u7"); a != "user:u7" || a.UserID() != "u7" || a.IsAgent() {
		t.Fatalf("UserAssignee = %q", a)
	}
	if !AssigneeAgent.IsAgent() || AssigneeAgent.UserID() != "" || AssigneeNone.Validate() != nil {
		t.Fatal("agent / none assignee")
	}
}

func TestColumnValidate(t *testing.T) {
	t.Parallel()
	ok := Column{ID: "c1", ProjectID: "p1", Name: "Doing", Position: 0, Category: CategoryInProgress}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		mut  func(*Column)
		want string
	}{
		"no name":      {func(c *Column) { c.Name = " " }, "name:column_name"},
		"long name":    {func(c *Column) { c.Name = strings.Repeat("a", MaxColumnNameLen+1) }, "name:column_name"},
		"bad category": {func(c *Column) { c.Category = "doing" }, "category:category"},
		"no category":  {func(c *Column) { c.Category = "" }, "category:category"},
		"negative wip": {func(c *Column) { c.WIPLimit = -1 }, "wipLimit:wip_limit"},
		"bad position": {func(c *Column) { c.Position = -1 }, "position:position"},
	} {
		col := ok
		c.mut(&col)
		if got := field(col.Validate()); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestValidateBoardColumns(t *testing.T) {
	t.Parallel()
	cols := DefaultColumns("p1", func() string { return "id" }, now)
	for i := range cols {
		cols[i].ID = string(rune('a' + i))
	}
	if err := ValidateColumns(cols); err != nil {
		t.Fatalf("default columns: %v", err)
	}
	var cats []Category
	for _, c := range cols {
		cats = append(cats, c.Category)
	}
	if strings.Join(categoryStrings(cats), ",") != "backlog,todo,in_progress,review,blocked,done" {
		t.Fatalf("default categories = %v", cats)
	}
	noDone := cols[:5]
	if field(ValidateColumns(noDone)) != "columns:done_column_required" {
		t.Fatal("a board without a done column was accepted")
	}
	many := make([]Column, 0, MaxColumns+1)
	for i := range MaxColumns + 1 {
		many = append(many, Column{ID: string(rune('a' + i)), ProjectID: "p1", Name: "c", Position: i, Category: CategoryDone})
	}
	if field(ValidateColumns(many)) != "columns:too_many_columns" {
		t.Fatal("too many columns accepted")
	}
	dup := append([]Column(nil), cols...)
	dup[1].Position = dup[0].Position
	if field(ValidateColumns(dup)) != "columns:duplicate_position" {
		t.Fatal("duplicate position accepted")
	}
}

func categoryStrings(cs []Category) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return out
}

func TestSettings(t *testing.T) {
	t.Parallel()
	s := Settings{ProjectID: "p1", Provider: ProviderLocal, Key: "DEMO", NextSeq: 1, BoardVersion: 1}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if n := s.TakeNumber(); n != 1 || s.NextSeq != 2 {
		t.Fatalf("TakeNumber = %d, next %d", n, s.NextSeq)
	}
	for name, mut := range map[string]func(*Settings){
		"provider": func(s *Settings) { s.Provider = "jira" },
		"key":      func(s *Settings) { s.Key = "x" },
		"seq":      func(s *Settings) { s.NextSeq = 0 },
		"map":      func(s *Settings) { s.StateMap = map[string]Category{"RUNNING": "doing"} },
		"state":    func(s *Settings) { s.StateMap = map[string]Category{"DANCING": CategoryDone} },
	} {
		c := s
		mut(&c)
		if c.Validate() == nil {
			t.Errorf("%s: invalid settings accepted", name)
		}
	}
}

// The default state map (RFC §3.5): where the agent moves a card when its workflow task changes state.
func TestCategoryForTaskState(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]Category{
		"CREATED": CategoryTodo, "ANALYZING": CategoryInProgress, "READY": CategoryInProgress,
		"AWAITING_APPROVAL": CategoryInProgress, "RUNNING": CategoryInProgress, "VERIFYING": CategoryReview,
		"BLOCKED": CategoryBlocked, "FAILED": CategoryBlocked, "COMPLETED": CategoryDone,
	} {
		if got, ok := CategoryForTaskState(state, nil); !ok || got != want {
			t.Errorf("%s -> %q %v, want %q", state, got, ok, want)
		}
	}
	if _, ok := CategoryForTaskState("CANCELLED", nil); ok {
		t.Error("a cancelled task must not move its card")
	}
	if got, _ := CategoryForTaskState("VERIFYING", map[string]Category{"VERIFYING": CategoryInProgress}); got != CategoryInProgress {
		t.Error("the project's state map does not override the default")
	}
}

func TestLinks(t *testing.T) {
	t.Parallel()
	if _, err := NewLink("a", "a", LinkBlocks); field(err) != "to:self_link" {
		t.Fatalf("self link: %v", err)
	}
	if _, err := NewLink("a", "b", "duplicates"); field(err) != "kind:link_kind" {
		t.Fatalf("kind: %v", err)
	}
	l, err := NewLink("b", "a", LinkRelates)
	if err != nil || l.From != "a" || l.To != "b" {
		t.Fatalf("relates is stored once, ordered: %+v %v", l, err)
	}
	if l, _ := NewLink("b", "a", LinkBlocks); l.From != "b" {
		t.Fatal("blocks keeps its direction")
	}
	// a blocks b, b blocks c: c blocks a would close a cycle
	blocks := map[string][]string{"a": {"b"}, "b": {"c"}}
	next := func(id string) []string { return blocks[id] }
	if err := CheckBlocksCycle("c", "a", next); !errors.Is(err, ErrLinkCycle) {
		t.Fatalf("cycle: %v", err)
	}
	if err := CheckBlocksCycle("a", "c", next); err != nil {
		t.Fatalf("no cycle: %v", err)
	}
}

func TestComment(t *testing.T) {
	t.Parallel()
	c := Comment{ID: "m1", IssueID: "i1", AuthorKind: AuthorUser, AuthorID: "u1", Body: "LGTM", CreatedAt: now}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Comment){
		"empty":  func(c *Comment) { c.Body = " " },
		"long":   func(c *Comment) { c.Body = strings.Repeat("a", MaxCommentBytes+1) },
		"author": func(c *Comment) { c.AuthorKind = "bot" },
	} {
		cc := c
		mut(&cc)
		if cc.Validate() == nil {
			t.Errorf("%s: invalid comment accepted", name)
		}
	}
}

func TestLabelValidate(t *testing.T) {
	t.Parallel()
	if err := (Label{ID: "l1", ProjectID: "p1", Name: "bug", Color: "#d14343"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, l := range []Label{{Name: "", Color: "#000000"}, {Name: strings.Repeat("a", MaxLabelNameLen+1), Color: "#000000"},
		{Name: "bug", Color: "red"}, {Name: "bug", Color: "#D14343"}} {
		if l.Validate() == nil {
			t.Errorf("label %+v accepted", l)
		}
	}
}
