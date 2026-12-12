// Command release-notes renders the GitHub Release notes (KIN-236): a short changelog grouped into bilingual
// sections, one line per KIN issue, from the pull requests merged since the previous release.
//
// It is deterministic and offline: scripts/release-notes.sh collects the input (merged PRs as `gh pr view --json`
// prints them, the migration files added, the commit messages) and this command only classifies and formats.
//
//	release-notes -prs prs.json [-migrations added.txt] [-commits log.txt] [-highlights v.md] [-repo URL] [-compare vA...vB]
//
// -highlights is the hand-written text for people (docs/releases/vX.Y.Z.md, KIN-295): it goes on top as it is, and the
// generated sections fold into one collapsed block under it.
//
// A PR's section comes from, in order: a label (feature, fix, improvement, security, maintenance; bug, enhancement
// and dependencies are aliases), a bot author or dependabot branch (maintenance), a Conventional Commits prefix
// (feat:, fix:, perf:, docs:, chore:, ...), then keywords and the first verb of the title; a title that is a noun
// phrase ("Passkey sign-in") is a new feature. Upgrade notes collect
// "BREAKING CHANGE:" and "Upgrade note:" lines, "[major]"/"type!:" titles, the "breaking" label and new migrations.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Category is the release-notes section of a change. Lower values win when one KIN issue spans several PRs.
type Category int

const (
	Security Category = iota
	Feature
	Fix
	Improvement
	Maintenance
)

var headings = map[Category]string{
	Feature:     "Новое / New features",
	Fix:         "Исправления / Fixes",
	Improvement: "Улучшения / Improvements",
	Security:    "Безопасность / Security",
	Maintenance: "Обслуживание / Maintenance",
}

// sectionOrder is the order the sections appear in; Maintenance is rendered last, collapsed.
var sectionOrder = []Category{Feature, Fix, Improvement, Security}

func (c Category) String() string { return headings[c] }

// Label, Author and PR mirror the fields of `gh pr view --json number,title,body,labels,author,headRefName,baseRefName`.
type Label struct {
	Name string `json:"name"`
}

type Author struct {
	Login string `json:"login"`
	IsBot bool   `json:"is_bot"`
}

type PR struct {
	Number      int     `json:"number"`
	Title       string  `json:"title"`
	Body        string  `json:"body"`
	Labels      []Label `json:"labels"`
	Author      Author  `json:"author"`
	HeadRefName string  `json:"headRefName"`
	BaseRefName string  `json:"baseRefName"`
}

// Input is everything the notes are made of.
type Input struct {
	PRs        []PR
	Migrations []string // paths of migration files added in the release
	Commits    string   // full messages of the commits in the release (for BREAKING CHANGE footers)
	RepoURL    string   // e.g. https://github.com/owner/repo; empty = plain "#n" references
	Compare    string   // e.g. v0.1.0...v0.2.0; empty = no "Full changelog" link
	Highlights string   // hand-written Markdown shown first, verbatim; blank = none
}

var (
	kinID        = regexp.MustCompile(`\bKIN-(\d+)\b`)
	leadingID    = regexp.MustCompile(`^\s*(\[KIN-\d+\]|KIN-\d+(,\s*KIN-\d+)*:)\s*`)
	conventional = regexp.MustCompile(`^(?i)(feat|feature|fix|perf|docs?|chore|ci|test|build|refactor|style|revert|security|sec)(\([^)]*\))?(!)?:\s*`)
	markers      = regexp.MustCompile(`\s*\[(minor|major)\]`)
	words        = regexp.MustCompile(`[a-z0-9]+`)
	breakingLine = regexp.MustCompile(`^BREAKING[ -]CHANGE:\s*(.+)$`)
	upgradeLine  = regexp.MustCompile(`^(?i)upgrade note:\s*(.+)$`)
)

var labelCategory = map[string]Category{
	"feature": Feature, "enhancement": Feature,
	"fix": Fix, "bug": Fix,
	"improvement": Improvement,
	"security":    Security,
	"maintenance": Maintenance, "dependencies": Maintenance,
}

var prefixCategory = map[string]Category{
	"feat": Feature, "feature": Feature,
	"fix":  Fix,
	"perf": Improvement, "doc": Improvement, "docs": Improvement, "refactor": Improvement, "style": Improvement,
	"revert": Fix,
	"chore":  Maintenance, "ci": Maintenance, "test": Maintenance, "build": Maintenance,
	"security": Security, "sec": Security,
}

var (
	securityStems    = []string{"secur", "harden", "vulnerab", "cve-", "secret", "privileg", "xss", "csrf", "ssrf", "injection", "redact"}
	maintenanceWords = set("flaky", "flake", "flakes", "lint", "linter", "toolchain", "dependabot", "test", "tests", "e2e")
	fixWords         = set("bug", "bugs", "crash", "crashes")
	fixVerbs         = set("fix", "repair", "correct", "resolve", "prevent", "stop", "restore", "avoid", "handle")
	featureVerbs     = set("add", "support", "introduce", "implement", "build", "show", "let", "allow", "enable",
		"create", "expose", "provide", "ship", "launch", "scaffold", "display", "install", "list", "link", "suggest",
		"capture", "collect", "provision", "run", "play", "send", "auto", "notify")
	// A title starting with any other known verb changes existing behaviour: an improvement. A title that starts
	// with none of the verbs is a noun phrase naming something new ("Passkey sign-in", "Runner terminal UI").
	improvementVerbs = set("improve", "speed", "optimize", "optimise", "polish", "refactor", "simplify", "document",
		"explain", "clarify", "rename", "tidy", "reduce", "limit", "tune", "update", "rework", "redesign", "keep",
		"make", "move", "wait", "await", "order", "enforce", "rank", "pick", "split", "free", "check", "raise",
		"close", "bound", "release", "apply", "ignore", "unlock", "purge", "end", "hold", "back", "reattach",
		"prepare", "materialize", "seed", "open", "fit", "accept", "require", "copy", "drop", "remove", "use",
		"mark", "hide", "reuse", "cache", "migrate", "replace", "change", "switch", "trim", "shorten", "lower",
		"increase", "decrease", "batch", "group", "sort", "retry", "retain", "clean", "streamline", "unify",
		"harmonise", "harmonize", "align", "adopt", "authorise", "authorize", "identify", "name", "mask", "audit",
		"fail", "never", "stabilise", "stabilize", "bump", "upgrade", "render", "deliver", "store", "persist")
)

func set(ws ...string) map[string]bool {
	m := make(map[string]bool, len(ws))
	for _, w := range ws {
		m[w] = true
	}
	return m
}

// escapeHTML keeps untrusted PR text from opening or closing HTML (the collapsed <details> block) in the notes.
var escapeHTML = strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace

// stripID removes a leading "KIN-n:" or "[KIN-n]".
func stripID(title string) string { return leadingID.ReplaceAllString(title, "") }

// summary turns a PR title into the human line: no issue id, no version markers, no Conventional prefix.
func summary(title string) string {
	s := markers.ReplaceAllString(stripID(title), "")
	s = strings.TrimSpace(conventional.ReplaceAllString(strings.TrimSpace(s), ""))
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return escapeHTML(string(unicode.ToUpper(r)) + s[n:])
}

func classify(pr PR) Category {
	for _, l := range pr.Labels {
		if c, ok := labelCategory[strings.ToLower(l.Name)]; ok {
			return c
		}
	}
	if pr.Author.IsBot || strings.HasPrefix(pr.HeadRefName, "dependabot/") {
		return Maintenance
	}
	t := markers.ReplaceAllString(stripID(pr.Title), "")
	if m := conventional.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
		return prefixCategory[strings.ToLower(m[1])]
	}
	lower := strings.ToLower(t)
	ws := words.FindAllString(lower, -1)
	if len(ws) == 0 {
		return Improvement
	}
	if ws[0] == "bump" {
		return Maintenance
	}
	for _, w := range ws {
		if maintenanceWords[w] {
			return Maintenance
		}
	}
	for _, stem := range securityStems {
		if strings.Contains(lower, stem) {
			return Security
		}
	}
	if fixVerbs[ws[0]] {
		return Fix
	}
	for _, w := range ws {
		if fixWords[w] {
			return Fix
		}
	}
	switch {
	case featureVerbs[ws[0]]:
		return Feature
	case improvementVerbs[ws[0]]:
		return Improvement
	}
	return Feature
}

func isBreaking(pr PR) bool {
	if strings.Contains(pr.Title, "[major]") {
		return true
	}
	for _, l := range pr.Labels {
		if strings.EqualFold(l.Name, "breaking") {
			return true
		}
	}
	m := conventional.FindStringSubmatch(strings.TrimSpace(stripID(pr.Title)))
	return m != nil && m[3] == "!"
}

// matchLines returns the captured text of every line of s matching re.
func matchLines(s string, re *regexp.Regexp) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if m := re.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			out = append(out, escapeHTML(strings.TrimSpace(m[1])))
		}
	}
	return out
}

type entry struct {
	kin      int // 0 = no KIN id
	key      string
	category Category
	summary  string
	prs      []PR // sorted by number
}

func (e *entry) id() string {
	if e.kin == 0 {
		return ""
	}
	return "KIN-" + strconv.Itoa(e.kin)
}

func less(a, b *entry) bool {
	if (a.kin == 0) != (b.kin == 0) {
		return a.kin != 0
	}
	if a.kin != b.kin {
		return a.kin < b.kin
	}
	return a.prs[0].Number < b.prs[0].Number
}

func group(prs []PR) []*entry {
	byKey := map[string]*entry{}
	var out []*entry
	for _, pr := range prs {
		if pr.HeadRefName == "dev" || strings.HasPrefix(pr.HeadRefName, "release/") { // the release PR into main itself
			continue
		}
		e := &entry{key: "#" + strconv.Itoa(pr.Number)}
		if m := kinID.FindStringSubmatch(pr.Title); m != nil {
			e.kin, _ = strconv.Atoi(m[1])
		} else if m := kinID.FindStringSubmatch(pr.HeadRefName); m != nil {
			e.kin, _ = strconv.Atoi(m[1])
		}
		if e.kin != 0 {
			e.key = e.id()
		}
		if prev, ok := byKey[e.key]; ok {
			prev.prs = append(prev.prs, pr)
			continue
		}
		e.prs = []PR{pr}
		byKey[e.key] = e
		out = append(out, e)
	}
	for _, e := range out {
		sort.Slice(e.prs, func(i, j int) bool { return e.prs[i].Number < e.prs[j].Number })
		e.category = Maintenance
		for _, pr := range e.prs {
			if c := classify(pr); c < e.category {
				e.category = c
			}
		}
		for _, pr := range e.prs { // the summary of the first PR in the winning section
			if classify(pr) == e.category {
				e.summary = summary(pr.Title)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

func (in Input) prLink(n int) string {
	if in.RepoURL == "" {
		return "#" + strconv.Itoa(n)
	}
	return fmt.Sprintf("[#%d](%s/pull/%d)", n, strings.TrimSuffix(in.RepoURL, "/"), n)
}

// refs renders "(KIN-1, [#2](…), [#3](…))" for an entry, or for a single PR of it.
func (in Input) refs(e *entry, prs []PR) string {
	var parts []string
	if id := e.id(); id != "" {
		parts = append(parts, id)
	}
	for _, pr := range prs {
		parts = append(parts, in.prLink(pr.Number))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func normalize(s string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "."))
}

func (in Input) upgradeNotes(entries []*entry) []string {
	var breaking, upgrades []string
	seen := map[string]bool{}
	for _, e := range entries {
		for _, pr := range e.prs {
			body := strings.ReplaceAll(pr.Body, "\r", "")
			texts := matchLines(body, breakingLine)
			if len(texts) == 0 && isBreaking(pr) {
				texts = []string{summary(pr.Title)}
			}
			for _, t := range texts {
				if !seen[normalize(t)] {
					seen[normalize(t)] = true
					breaking = append(breaking, fmt.Sprintf("**Breaking:** %s %s", t, in.refs(e, []PR{pr})))
				}
			}
			for _, t := range matchLines(body, upgradeLine) {
				upgrades = append(upgrades, fmt.Sprintf("%s %s", t, in.refs(e, []PR{pr})))
			}
		}
	}
	for _, t := range matchLines(strings.ReplaceAll(in.Commits, "\r", ""), breakingLine) {
		if !seen[normalize(t)] {
			seen[normalize(t)] = true
			breaking = append(breaking, "**Breaking:** "+t)
		}
	}
	notes := append(breaking, upgrades...)
	if len(in.Migrations) > 0 {
		names := make([]string, 0, len(in.Migrations))
		for _, m := range in.Migrations {
			names = append(names, path.Base(strings.TrimSpace(m)))
		}
		sort.Strings(names)
		notes = append(notes, "New database migrations, applied automatically on start (back up the data directory first): `"+
			strings.Join(names, "`, `")+"`")
	}
	return notes
}

func bullets(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("- " + l + "\n")
	}
	return b.String()
}

// Render produces the Markdown release notes. The output depends only on the input, not on its order.
func Render(in Input) string {
	entries := group(in.PRs)
	lines := map[Category][]string{}
	for _, e := range entries {
		lines[e.category] = append(lines[e.category], e.summary+" "+in.refs(e, e.prs))
	}
	var blocks []string
	for _, c := range sectionOrder {
		if len(lines[c]) > 0 {
			blocks = append(blocks, "## "+headings[c]+"\n\n"+bullets(lines[c]))
		}
	}
	if notes := in.upgradeNotes(entries); len(notes) > 0 {
		blocks = append(blocks, "## Обновление / Upgrade notes\n\n"+bullets(notes))
	}
	if m := lines[Maintenance]; len(m) > 0 {
		blocks = append(blocks, fmt.Sprintf("<details><summary>%s (%d)</summary>\n\n%s\n</details>\n",
			headings[Maintenance], len(m), bullets(m)))
	}
	if len(blocks) == 0 {
		blocks = append(blocks, "Без заметных изменений / No notable changes.\n")
	}
	if h := strings.TrimSpace(in.Highlights); h != "" {
		blocks = []string{h + "\n", "<details><summary>Все изменения по задачам / All changes by issue</summary>\n\n" +
			strings.Join(blocks, "\n") + "\n</details>\n"}
	}
	if in.Compare != "" && in.RepoURL != "" {
		blocks = append(blocks, fmt.Sprintf("**Full changelog:** %s/compare/%s\n", strings.TrimSuffix(in.RepoURL, "/"), in.Compare))
	}
	return strings.Join(blocks, "\n")
}

func run(args []string, w io.Writer) error {
	fs := flag.NewFlagSet("release-notes", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	prsFile := fs.String("prs", "", "JSON array of merged PRs (gh pr view --json ...)")
	migFile := fs.String("migrations", "", "file listing the migration files added, one per line")
	commitsFile := fs.String("commits", "", "file with the full commit messages of the release")
	highlightsFile := fs.String("highlights", "", "Markdown file shown first, above the collapsed generated notes")
	in := Input{}
	fs.StringVar(&in.RepoURL, "repo", "", "repository URL for PR links")
	fs.StringVar(&in.Compare, "compare", "", "compare range for the full changelog link, e.g. v0.1.0...v0.2.0")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *prsFile == "" {
		return errors.New("-prs is required")
	}
	raw, err := os.ReadFile(*prsFile)
	if err != nil {
		return fmt.Errorf("reading PRs: %w", err)
	}
	if err := json.Unmarshal(raw, &in.PRs); err != nil {
		return fmt.Errorf("parsing %s: %w", *prsFile, err)
	}
	if *migFile != "" {
		b, err := os.ReadFile(*migFile)
		if err != nil {
			return fmt.Errorf("reading migrations: %w", err)
		}
		in.Migrations = strings.Fields(string(b))
	}
	if *commitsFile != "" {
		b, err := os.ReadFile(*commitsFile)
		if err != nil {
			return fmt.Errorf("reading commits: %w", err)
		}
		in.Commits = string(b)
	}
	if *highlightsFile != "" {
		b, err := os.ReadFile(*highlightsFile)
		if err != nil {
			return fmt.Errorf("reading highlights: %w", err)
		}
		in.Highlights = string(b)
	}
	_, err = io.WriteString(w, Render(in))
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release-notes:", err)
		os.Exit(1)
	}
}
