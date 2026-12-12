package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/want.md")

func fixture(t *testing.T) Input {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "prs.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prs []PR
	if err := json.Unmarshal(raw, &prs); err != nil {
		t.Fatal(err)
	}
	migrations, err := os.ReadFile(filepath.Join("testdata", "migrations.txt"))
	if err != nil {
		t.Fatal(err)
	}
	commits, err := os.ReadFile(filepath.Join("testdata", "commits.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return Input{
		PRs:        prs,
		Migrations: strings.Fields(string(migrations)),
		Commits:    string(commits),
		RepoURL:    "https://github.com/acme/app",
		Compare:    "v0.1.0...v0.2.0",
	}
}

// The golden file shows the whole format: bilingual sections in a fixed order, one line per KIN id with all of
// its PR links, upgrade notes from markers and migrations, bots in the collapsed Maintenance section, the
// dev -> main release PR left out.
func TestRenderMatchesGolden(t *testing.T) {
	t.Parallel()
	got := Render(fixture(t))
	path := filepath.Join("testdata", "want.md")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("notes differ from %s (go test ./cmd/release-notes -update to rewrite)\n--- got ---\n%s", path, got)
	}
}

func TestRenderIsDeterministicForAnyInputOrder(t *testing.T) {
	t.Parallel()
	in := fixture(t)
	want := Render(in)
	rev := make([]PR, len(in.PRs))
	for i, pr := range in.PRs {
		rev[len(in.PRs)-1-i] = pr
	}
	in.PRs = rev
	if got := Render(in); got != want {
		t.Errorf("reversed input changed the notes:\n%s", got)
	}
}

func TestRenderOmitsEmptySections(t *testing.T) {
	t.Parallel()
	got := Render(Input{PRs: []PR{{Number: 5, Title: "KIN-9: fix the login redirect"}}, RepoURL: "https://x/y"})
	want := "## Исправления / Fixes\n\n- Fix the login redirect (KIN-9, [#5](https://x/y/pull/5))\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderWithNothingToReport(t *testing.T) {
	t.Parallel()
	got := Render(Input{})
	if got != "Без заметных изменений / No notable changes.\n" {
		t.Errorf("got %q", got)
	}
}

func TestClassify(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		pr   PR
		want Category
	}{
		{"label wins over keywords", PR{Title: "KIN-1: add a thing", Labels: []Label{{Name: "security"}}}, Security},
		{"maintenance label", PR{Title: "KIN-1: add a thing", Labels: []Label{{Name: "maintenance"}}}, Maintenance},
		{"bot author", PR{Title: "Update actions/checkout", Author: Author{Login: "app/dependabot", IsBot: true}}, Maintenance},
		{"dependabot branch", PR{Title: "bump x", HeadRefName: "dependabot/npm_and_yarn/x"}, Maintenance},
		{"conventional feat", PR{Title: "KIN-1: feat: rate limits"}, Feature},
		{"conventional fix with scope", PR{Title: "fix(web): broken link"}, Fix},
		{"conventional perf", PR{Title: "perf: cache the tree"}, Improvement},
		{"conventional chore", PR{Title: "KIN-1: chore: tidy"}, Maintenance},
		{"conventional ci", PR{Title: "ci: cache go modules"}, Maintenance},
		{"security keyword", PR{Title: "KIN-1: redact secrets in logs"}, Security},
		{"vulnerability keyword", PR{Title: "KIN-1: patch a vulnerability in the parser"}, Security},
		{"fix verb", PR{Title: "KIN-1: repair the broken export"}, Fix},
		{"prevent verb", PR{Title: "KIN-1: prevent a double submit"}, Fix},
		{"feature verb", PR{Title: "KIN-1: support SSH runners"}, Feature},
		{"flaky test is maintenance", PR{Title: "KIN-1: stabilise the flaky e2e test"}, Maintenance},
		{"bump is maintenance", PR{Title: "KIN-1: bump Node to 26"}, Maintenance},
		{"improvement verb", PR{Title: "KIN-1: await the tile counts"}, Improvement},
		{"noun phrase is a new feature", PR{Title: "KIN-1: Passkey registration and management API"}, Feature},
		{"noun phrase with a verb later", PR{Title: "KIN-1: Owner recovery removes the linked Telegram"}, Feature},
		{"flaky beats a security word", PR{Title: "KIN-1: fix flaky TestScrub (allocation-free SecretKey)"}, Maintenance},
		{"tests are maintenance", PR{Title: "KIN-1: make web tests tolerate a loaded machine"}, Maintenance},
		{"CI as a product word is not maintenance", PR{Title: "KIN-1: agent workload manager for CI runners"}, Feature},
		{"regression suite is not a fix", PR{Title: "KIN-1: Playwright visual regression suite over the demo data"}, Feature},
		{"crash is a fix", PR{Title: "KIN-1: no crash on empty plans"}, Fix},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := classify(c.pr); got != c.want {
				t.Errorf("classify(%q) = %v, want %v", c.pr.Title, got, c.want)
			}
		})
	}
}

func TestSummaryStripsIDsMarkersAndPrefixes(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"KIN-1: add pools [minor]":               "Add pools",
		"KIN-12: feat(api)!: new tokens [major]": "New tokens",
		"build(deps): bump x from 1 to 2":        "Bump x from 1 to 2",
		"Release: GitHub runners":                "Release: GitHub runners",
		"KIN-3:   trailing spaces   ":            "Trailing spaces",
		"[KIN-4] fix the thing":                  "Fix the thing",
	}
	for title, want := range cases {
		if got := summary(title); got != want {
			t.Errorf("summary(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestBreakingMarkers(t *testing.T) {
	t.Parallel()
	got := Render(Input{PRs: []PR{
		{Number: 1, Title: "KIN-1: feat!: new config format"},
		{Number: 2, Title: "KIN-2: remove a flag", Labels: []Label{{Name: "breaking"}}},
	}, RepoURL: "https://x/y"})
	for _, want := range []string{
		"- **Breaking:** New config format (KIN-1, [#1](https://x/y/pull/1))",
		"- **Breaking:** Remove a flag (KIN-2, [#2](https://x/y/pull/2))",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestMainReadsFilesAndWritesNotes(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	err := run([]string{
		"-prs", filepath.Join("testdata", "prs.json"),
		"-migrations", filepath.Join("testdata", "migrations.txt"),
		"-commits", filepath.Join("testdata", "commits.txt"),
		"-repo", "https://github.com/acme/app",
		"-compare", "v0.1.0...v0.2.0",
	}, &out)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "want.md"))
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Errorf("run output differs from want.md:\n%s", out.String())
	}
	if err := run([]string{"-prs", filepath.Join("testdata", "missing.json")}, &out); err == nil {
		t.Error("a missing -prs file must be an error")
	}
	if err := run([]string{}, &out); err == nil {
		t.Error("-prs is required")
	}
}

// PR titles and notes are untrusted text: HTML in them must not break the collapsed Maintenance block.
func TestRenderEscapesHTML(t *testing.T) {
	t.Parallel()
	got := Render(Input{PRs: []PR{
		{Number: 1, Title: "chore: tidy </details> <b>x</b>", Body: "Upgrade note: run <script>"},
	}})
	if strings.Count(got, "</details>") != 1 || strings.Contains(got, "<b>") || strings.Contains(got, "<script>") {
		t.Errorf("unescaped HTML:\n%s", got)
	}
	if !strings.Contains(got, "&lt;/details&gt;") {
		t.Errorf("want the escaped title:\n%s", got)
	}
}

// KIN-295: hand-written highlights come first and verbatim; everything generated folds into one collapsed block.
func TestRenderPutsHighlightsFirstAndCollapsesTheRest(t *testing.T) {
	t.Parallel()
	in := fixture(t)
	plain := Render(in)
	in.Highlights = "\n# Что нового\n\n- <b>Доска</b>\n\n"
	got := Render(in)
	if !strings.HasPrefix(got, "# Что нового\n\n- <b>Доска</b>\n\n<details><summary>Все изменения по задачам / All changes by issue</summary>\n\n") {
		t.Fatalf("highlights are not on top of the collapsed block:\n%s", got)
	}
	head, rest, _ := strings.Cut(got, "<details>")
	if strings.Contains(head, "## Новое / New features") || !strings.Contains(rest, "## Новое / New features") {
		t.Errorf("generated sections must be inside the collapsed block:\n%s", got)
	}
	const link = "**Full changelog:** https://github.com/acme/app/compare/v0.1.0...v0.2.0\n"
	if !strings.HasSuffix(got, "</details>\n\n"+link) {
		t.Errorf("the compare link must stay visible at the end:\n%s", got)
	}
	for _, line := range strings.Split(plain, "\n") {
		if !strings.Contains(got, line) {
			t.Errorf("generated line lost: %q", line)
		}
	}
}

// KIN-295: blank highlights change nothing.
func TestRenderIgnoresBlankHighlights(t *testing.T) {
	t.Parallel()
	in := fixture(t)
	want := Render(in)
	in.Highlights = " \n\n"
	if got := Render(in); got != want {
		t.Errorf("blank highlights changed the notes:\n%s", got)
	}
}

// KIN-295: a release branch's pull request into main is the release itself, like dev -> main.
func TestRenderLeavesOutReleaseBranchPR(t *testing.T) {
	t.Parallel()
	got := Render(Input{PRs: []PR{
		{Number: 9, Title: "[minor] Release v0.2.0: board", HeadRefName: "release/v0.2.0"},
		{Number: 8, Title: "KIN-8: add a board", HeadRefName: "feature/KIN-8-board"},
	}})
	if strings.Contains(got, "#9") || !strings.Contains(got, "#8") {
		t.Errorf("notes: %s", got)
	}
}
