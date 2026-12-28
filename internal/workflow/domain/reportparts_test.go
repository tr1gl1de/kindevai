package domain

import (
	"strings"
	"testing"
	"time"
)

func twoPartReport(t *testing.T) Report {
	t.Helper()
	r := newTestReport(t)
	r.Plan([]RepositoryInfo{{Name: "acme/web"}, {Name: "acme/app", Main: true}, {Name: "acme/lib"}})
	return r
}

func startPart(t *testing.T, r *Report, at time.Time) {
	t.Helper()
	if err := r.Start("r1", "claude", "", time.Hour, at); err != nil {
		t.Fatal(err)
	}
}

// KIN-707 AC1, AC3: the main repository comes first; every part takes an equal share of what is left of the report's
// limits, interrupted runs count, and a retry starts anew.
func TestReportPartsShareTheLimits(t *testing.T) {
	t.Parallel()
	r := twoPartReport(t)
	if r.Part().Repository != "acme/app" || r.Parts[1].Repository != "acme/web" || r.Parts[2].Repository != "acme/lib" {
		t.Fatalf("order %+v", r.Parts)
	}
	const limit, tokens = 30 * time.Minute, 300_000
	share := func(d time.Duration, n int64, code ReportError) {
		t.Helper()
		if gd, gn, gc := r.Share(limit, tokens); gd != d || gn != n || gc != code {
			t.Fatalf("share %v %d %q, want %v %d %q", gd, gn, gc, d, n, code)
		}
	}
	share(10*time.Minute, 100_000, "")
	startPart(t, &r, reportAt)
	r.Spend(AgentUsage{InputTokens: 10_000, OutputTokens: 5_000, CacheWriteTokens: 5_000, CacheReadTokens: 900_000})
	if err := r.Requeue(true, reportAt.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	share(9*time.Minute, 280_000/3, "")
	startPart(t, &r, reportAt)
	if more, err := r.EndPart("", "", reportAt.Add(7*time.Minute)); !more || err != nil || r.State != ReportQueued || r.Holds("r1", 2) {
		t.Fatalf("first part %+v %v", r, err)
	}
	share(10*time.Minute, 140_000, "")
	startPart(t, &r, reportAt)
	if more, err := r.EndPart(ReportErrTimeout, "slow", reportAt.Add(19*time.Minute+30*time.Second)); !more || err != nil {
		t.Fatal(more, err)
	}
	share(0, 0, ReportErrTimeout)
	r.Parts[1].Worked, r.Parts[1].Tokens = 0, 275_000
	share(0, 0, ReportErrBudget)
	if err := r.Stop(reportAt); err != nil || r.Retry(reportAt) != nil || r.Parts != nil || r.Worked() != 0 {
		t.Fatalf("retried %+v", r)
	}
}

// KIN-707 AC2: a report is done when any part is; failed ones are named with their reasons when none is.
func TestReportOutcome(t *testing.T) {
	t.Parallel()
	r := twoPartReport(t)
	for range r.Parts {
		if _, err := r.EndPart(ReportErrCheckout, strings.Repeat("я", MaxReasonLen), reportAt); err != nil {
			t.Fatal(err)
		}
	}
	code, why := r.Outcome()
	if code != ReportErrCheckout || len(why) > MaxReasonLen || !strings.Contains(why, "acme/app: я") || !strings.Contains(why, "acme/lib: я") {
		t.Fatalf("%q %q", code, why)
	}
	r.Parts[1].State = ReportPartDone
	if code, _ := r.Outcome(); code != "" || r.FailedParts() != 2 {
		t.Fatalf("one is done: %q", code)
	}
	if _, err := r.EndPart("", "", reportAt); err == nil {
		t.Fatal("no part is left to end")
	}
}

// KIN-707 AC1, AC2: the table of contents names every repository, its documents and why one is missing; untrusted text
// stays text.
func TestReportIndex(t *testing.T) {
	t.Parallel()
	r := Report{Title: "Logic <img src=x> [a](b)", Brief: "b", Parts: []ReportPart{{Repository: "acme/app", State: ReportPartDone},
		{Repository: "acme/web", State: ReportPartFailed, Error: ReportErrCheckout, Reason: "no `x`\n# access"},
		{Repository: "acme/lib", State: ReportPartFailed, Error: ReportErrTimeout, Reason: "slow"}}}
	docs := []ReportDocument{{"acme/app", "a b.md", "x"}, {"acme/lib", "l.md", "x"}}
	in := ReportIndex(r, docs, "")
	for _, want := range []string{`# Logic \<img src=x\> \[a\](b)`, "## acme/app\n\n- [`a b.md`](acme/app/a%20b.md)\n",
		"## acme/web\n\nNot covered: no access to the repository (`no 'x' # access`).\n",
		"## acme/lib\n\nIncomplete: the time ran out (`slow`).\n\n- [`l.md`](acme/lib/l.md)\n"} {
		if !strings.Contains(in, want) {
			t.Errorf("no %q in\n%s", want, in)
		}
	}
	r.Brief = "Опиши всё"
	if out := ReportIndex(r, docs, "x.zip"); !strings.Contains(out, "`x.zip`") || !strings.Contains(out, "- `acme/app/a b.md`\n") ||
		!strings.Contains(out, "Не вошёл: нет доступа к репозиторию") {
		t.Errorf("outside the archive\n%s", out)
	}
	for code := range indexEN.why {
		if indexRU.why[code] == "" {
			t.Errorf("no Russian words for %s", code)
		}
	}
}

func TestReportFileStem(t *testing.T) {
	t.Parallel()
	for title, want := range map[string]string{"Business logic": "Business logic", "../a/b: c?": "a b c", "...": "report",
		strings.Repeat("я", 200): strings.Repeat("я", 58)} {
		if got := ReportFileStem(title); got != want {
			t.Errorf("%q = %q, want %q", title, got, want)
		}
	}
}

// KIN-707: two parts may use the same name; the number of documents is a part's limit, their size the report's.
func TestSaveDocumentCountsByPart(t *testing.T) {
	t.Parallel()
	docs := []ReportDocument{{"acme/app", "logic.md", "one"}}
	if d, err := SaveDocument(docs, "acme/web", "logic.md", "two", true); err != nil || d != (ReportDocument{"acme/web", "logic.md", "two"}) {
		t.Fatalf("%+v %v", d, err)
	}
	for i := range MaxReportDocuments {
		docs = append(docs, ReportDocument{"acme/app", string(rune('a'+i)) + ".md", strings.Repeat("x", MaxReportBytes/MaxReportDocuments)})
	}
	if _, err := SaveDocument(docs, "acme/web", "n.md", "x", false); err != nil {
		t.Fatalf("another part's documents do not count: %v", err)
	}
	if _, err := SaveDocument(docs, "acme/web", "n.md", strings.Repeat("x", 100), false); err == nil {
		t.Fatal("their size does")
	}
}

func TestReportPromptNamesItsPart(t *testing.T) {
	t.Parallel()
	r := twoPartReport(t)
	repos := []RepositoryInfo{{Name: "acme/web"}, {Name: "acme/app"}}
	if p := ReportPrompt(r, repos, "acme/web"); !strings.Contains(p, "This run writes the part on acme/web only.") {
		t.Fatal(p)
	}
	r.Parts = r.Parts[:1]
	if p := ReportPrompt(r, repos[1:], "acme/app"); strings.Contains(p, "one run for each") {
		t.Fatal(p)
	}
}
