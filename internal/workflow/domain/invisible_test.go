package domain

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// KIN-618: what a person approves is what the agent gets and what goes to GitHub, so what they cannot see is dropped
// where untrusted text enters. hidden has one character of every class the older, narrower checks let through.
const (
	hidden  = "\U000E0070\u00ad\u2062\u206a\u200b\u3164\u115f\u2800\u034f\U000E0100\u180e\ufe01\ufe01"
	visible = "Почини вход \U0001F468\u200d\U0001F4BB \u2764\ufe0f"
	dirty   = "Почини" + hidden + " вход \U0001F468\u200d\U0001F4BB \u2764\ufe0f"
)

func hiddenPlan(text string) Plan {
	return Plan{Risk: RiskL2, Summary: text + "\n" + text, Contracts: []string{text}, Docs: []string{text},
		Migrations: []string{text}, Tests: []string{text},
		Repositories: []PlanRepository{{Repository: "app", Why: text}},
		Steps:        []PlanStep{{Key: "a", Title: text, Repository: "app", Scope: []string{"internal/a"}}}}
}

func TestPlanRevisionStoresOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	rev, err := NewPlanRevision("t1", 1, hiddenPlan(dirty), RiskL2, []string{"app"}, "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := NewPlanRevision("t1", 1, hiddenPlan(visible), RiskL2, []string{"app"}, "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := rev.Plan().CanonicalJSON()
	clean, _ := want.Plan().CanonicalJSON()
	if string(got) != string(clean) || rev.Hash() != want.Hash() || rev.Plan().HasHiddenText() {
		t.Fatalf("%s", got)
	}
}

func TestPlanPathsAndKeysWithHiddenCharactersAreRefused(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Plan){
		"scope":      func(p *Plan) { p.Steps[0].Scope = []string{"internal/\u200ba"} },
		"key":        func(p *Plan) { p.Steps[0].Key = "a\u200b" },
		"repository": func(p *Plan) { p.Steps[0].Repository = "a\u200bpp" },
		"reads":      func(p *Plan) { p.Steps[0].Reads = []string{"li\u200bb"} },
		"depends":    func(p *Plan) { p.Steps[0].DependsOn = []string{"b\u200b"} },
		"capability": func(p *Plan) { p.Steps[0].Capabilities = []string{"go\u200b"} },
		"title only": func(p *Plan) { p.Steps[0].Title = "\U000E0070\u3164" },
	} {
		p := hiddenPlan("text")
		change(&p)
		var ve *ValidationError
		if err := ValidatePlan(p, []string{"app", "lib"}); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A revision stored before keeps its bytes and hash: it loads, and says that it cannot be approved.
func TestStoredPlanWithHiddenCharactersKeepsItsHash(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]Plan{
		"text":  hiddenPlan(dirty),
		"scope": {Risk: RiskL2, Steps: []PlanStep{{Key: "a", Title: "A", Repository: "app", Scope: []string{"a\u3164"}}}},
	} {
		raw, err := p.CanonicalJSON()
		if err != nil {
			t.Fatal(err)
		}
		hash, err := p.Hash()
		if err != nil {
			t.Fatal(err)
		}
		rev, err := RestorePlanRevision("t1", 1, raw, hash, RiskL2, "u1", t0)
		if err != nil || rev.Hash() != hash || !rev.Plan().HasHiddenText() {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDecisionRequestAndAnswerStoreOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(map[string]any{"version": 1, "kind": "choice", "question": dirty, "options": []map[string]string{
		{"id": "a", "label": dirty, "detail": dirty + "\n" + dirty}, {"id": "b", "label": "B"}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseDecisionRequest(raw)
	if err != nil || r.Question != visible || r.Options[0].Label != visible || r.Options[0].Detail != visible+"\n"+visible {
		t.Fatalf("%+v %v", r, err)
	}
	d := NewDecision("d1", DecisionRef{}, r, t0, time.Hour)
	if _, err := d.AnswerText(hidden, "u1", t0); !errors.Is(err, ErrDecisionAnswer) {
		t.Fatalf("empty after cleaning: %v", err)
	}
	if _, err := d.AnswerText(dirty, "u1", t0); err != nil || d.Text != visible {
		t.Fatalf("%+q %v", d.Text, err)
	}
	// A request stored before is shown to the agent without what the person could not see.
	d.Request.Question, d.Text, d.Choice = dirty, "", "a"
	d.Request.Options[0].Label = dirty
	if block := DecisionAnswersBlock([]Decision{d}, 4<<10); strings.ContainsAny(block, "\u3164\u00ad\U000E0070") {
		t.Fatalf("%+q", block)
	}
}

func TestPullRequestAndHandoffTextsKeepOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	answer, err := json.Marshal(map[string]any{"summary": dirty, "report": dirty, "docs": []string{dirty},
		"openQuestions": []string{dirty}, "docsNotApplicable": dirty,
		"articles": []map[string]string{{"article": "KIN-A-1", "section": dirty, "content": dirty},
			{"article": "KIN-A-\u200b2", "section": "S", "content": "C"}},
		"pullRequest": map[string]string{"title": dirty, "body": dirty}})
	if err != nil {
		t.Fatal(err)
	}
	h := ParseHandoff(string(answer))
	for name, got := range map[string]string{"summary": h.Summary, "report": h.Report, "docs": h.Docs[0],
		"question": h.OpenQuestions[0], "reason": h.DocsNotApplicable, "title": h.PullRequest.Title, "body": h.PullRequest.Body,
		"section": h.Articles[0].Section, "content": h.Articles[0].Content} {
		if got != visible {
			t.Errorf("%s: %+q", name, got)
		}
	}
	if len(h.Articles) != 1 {
		t.Errorf("an article id is refused, not rewritten: %+q", h.Articles)
	}
	if title, body := PullRequestText(Task{}, "s", &PullRequestDraft{Title: dirty, Body: dirty}); title != visible || body != visible {
		t.Errorf("%+q %+q", title, body)
	}
	if h := ParseHandoff(dirty); h.Summary != visible {
		t.Errorf("plain answer: %+q", h.Summary)
	}
}

func TestReviewVerdictKeepsOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	verdict := func(file string) (Review, error) {
		raw, err := json.Marshal(map[string]any{"verdict": "changes_requested", "summary": dirty,
			"findings": []map[string]any{{"severity": "major", "file": file, "line": 1, "message": dirty}}})
		if err != nil {
			t.Fatal(err)
		}
		return ParseVerdict(string(raw))
	}
	r, err := verdict("a.go")
	if err != nil || r.Summary != visible || r.Findings[0].Message != visible {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := verdict("a\u200b.go"); err == nil {
		t.Fatal("a path is refused, not rewritten")
	}
}

func TestTitlesFeedbackAndContextKeepOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	task, err := NewTask("t1", "p1", dirty, "", "u1", t0)
	if err != nil || task.Title != visible {
		t.Fatalf("%+q %v", task.Title, err)
	}
	if changed, err := task.Retitle(dirty, t0); err != nil || changed {
		t.Fatalf("the same title: %v %v", changed, err)
	}
	if got := cleanFeedback(dirty + "\n" + dirty); got != visible+"\n"+visible {
		t.Errorf("feedback: %+q", got)
	}
	c := PlanningContext{IssueText: dirty, Note: dirty, Articles: []ContextArticle{{ID: "KIN-A-1", Title: dirty, Text: dirty}}}.Bounded()
	if c.IssueText != visible || c.Note != visible || c.Articles[0].Title != visible || c.Articles[0].Text != visible {
		t.Errorf("context: %+v", c)
	}
	_, body := ReleaseText("dev", "main", []ReleaseEntry{{PullRequest: 1, Title: dirty}}, 1, false)
	if !strings.Contains(body, "`"+visible+"`") {
		t.Errorf("release: %+q", body)
	}
}

// KIN-618 review: a joiner makes "internal/au\u200dth" read as "internal/auth" and miss the policy's rule for it.
func TestPathsThatReadAsAnotherAreRefused(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"internal/au\u200dth", "internal/au\u200cth", "a\ufe0f", "a\u2028b"} {
		p := hiddenPlan("text")
		p.Steps[0].Scope = []string{path}
		var ve *ValidationError
		if err := ValidatePlan(p, []string{"app"}); !errors.As(err, &ve) || ve.Code != "scope_path" {
			t.Errorf("scope %+q: %v", path, err)
		}
		if !p.HasHiddenText() || !p.HasHiddenPaths() {
			t.Errorf("stored scope %+q passes", path)
		}
		raw, err := json.Marshal(map[string]any{"verdict": "changes_requested", "summary": "s",
			"findings": []map[string]any{{"severity": "major", "file": path, "line": 1, "message": "m"}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseVerdict(string(raw)); err == nil {
			t.Errorf("finding file %+q passes", path)
		}
	}
	if hiddenPlan(dirty).HasHiddenPaths() {
		t.Error("hidden text is no hidden path")
	}
}

func TestReportLinksAreRemovedFromTheCleanedText(t *testing.T) {
	t.Parallel()
	for _, link := range []string{"http\u200b://evil.example/x", "https:\u00ad//evil.example/x", "ftp\u2060://evil.example/x"} {
		if h := ParseHandoff(`{"summary":"s","report":"see ` + link + ` now"}`); strings.Contains(h.Report, "evil") {
			t.Errorf("%+q: %+q", link, h.Report)
		}
	}
}

// A plan, context and title stored before reach every agent without what the person could not see; the plan's bytes
// and hash are not touched.
func TestPromptsAreBuiltFromTheSeenText(t *testing.T) {
	t.Parallel()
	p := hiddenPlan(dirty)
	task := Task{ID: "t1", Title: dirty}
	c := PlanningContext{IssueText: dirty, Articles: []ContextArticle{{ID: "KIN-A-1", Title: dirty, Text: dirty}}}
	before, err := p.Hash()
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{
		"step":       StepPrompt(task, p, p.Steps[0], c, nil, false),
		"implement":  ImplementerPrompt(ImplementerInput{Task: task, Plan: p, Step: p.Steps[0], Context: c}),
		"review":     ReviewPrompt(ReviewInput{Task: task, Plan: p, Step: p.Steps[0], Context: c}),
		"planner":    PlannerPrompt(PlannerInput{Task: task, Context: c}),
		"discussion": DiscussionPrompt(DiscussionInput{Task: task, Plan: p, Context: c, Message: "m"}),
	} {
		if strings.ContainsAny(got, "\u3164\u00ad\U000E0070\u034f") {
			t.Errorf("%s: %+q", name, got)
		}
	}
	if after, _ := p.Hash(); after != before || !p.HasHiddenText() {
		t.Error("the stored plan changed")
	}
}

func TestAnswersKeepOnlyWhatIsSeen(t *testing.T) {
	t.Parallel()
	a := NewAnswer("a1", DiscussionMessage{}, 1, "claude", "m", dirty, AgentUsage{}, 0, "r1", t0)
	b := NewChatAnswer("a2", ChatTurn{}, "claude", "m", dirty, AgentUsage{}, 0, t0)
	if a.Text != visible || b.Text != visible {
		t.Errorf("%+q %+q", a.Text, b.Text)
	}
}
