package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
	t0    = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
)

func obs(runner, hash string, at time.Time, dropped ...string) Observation {
	return Observation{ProjectID: "p1", Repository: "acme/app", RunnerID: runner, SeenAt: at,
		Files: []File{{Path: ClaudeSettings, SHA256: hash}}, Repo: Layer{Deny: []string{"Bash(rm:*)"}}, Dropped: dropped}
}

func TestNewApprovalChecksTheRequest(t *testing.T) {
	t.Parallel()
	ok := []string{"Bash(make lint)", "Bash(make lint)", "Bash(curl:*)"}
	a, err := NewApproval("p1", "acme/app", ClaudeSettings, hashA, ok)
	if err != nil || !slices.Equal(a.Allow, []string{"Bash(curl:*)", "Bash(make lint)"}) {
		t.Fatalf("approval %+v, %v", a, err)
	}
	many := make([]string, MaxApprovedLines+1)
	for i := range many {
		many[i] = "Bash(x" + strings.Repeat("y", i) + ")"
	}
	for name, c := range map[string]struct {
		repo, path, sha string
		allow           []string
	}{
		"repository":          {"acme", ClaudeSettings, hashA, ok},
		"codex config":        {"acme/app", ".codex/config.toml", hashA, ok},
		"settings.local.json": {"acme/app", ".claude/settings.local.json", hashA, ok},
		"hash":                {"acme/app", ClaudeSettings, strings.ToUpper(hashA), ok},
		"no lines":            {"acme/app", ClaudeSettings, hashA, nil},
		"bad line":            {"acme/app", ClaudeSettings, hashA, []string{"Bash(x)\n"}},
		"too many":            {"acme/app", ClaudeSettings, hashA, many},
	} {
		var ve *ValidationError
		if _, err := NewApproval("p1", c.repo, c.path, c.sha, c.allow); !errors.As(err, &ve) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}
}

// AC (KIN-425): only lines a runner reported dropped for exactly this content can be approved.
func TestApprovalMustBeOfferedForTheExactHash(t *testing.T) {
	t.Parallel()
	seen := []Observation{obs("r1", hashA, t0, "Bash(make lint)"), obs("r2", hashA, t0.Add(time.Second), "Bash(curl:*)", "Bash(make lint)")}
	a, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash(make lint)", "Bash(curl:*)"})
	if err := a.Offered(seen); err != nil {
		t.Errorf("offered: %v", err)
	}
	b, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashB, []string{"Bash(make lint)"})
	if err := b.Offered(seen); !errors.Is(err, ErrStaleHash) {
		t.Errorf("other hash: %v", err)
	}
	c, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash"})
	if err := c.Offered(seen); !errors.Is(err, ErrNotDropped) {
		t.Errorf("line not dropped: %v", err)
	}
}

// AC (KIN-425): an approval with a stale hash (the file changed since) is ignored: marked stale and never sent.
func TestStaleApprovalIsNotSent(t *testing.T) {
	t.Parallel()
	a, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash(make lint)"})
	current := []Observation{obs("r1", hashA, t0, "Bash(make lint)")}
	if got := Sendable([]Approval{a}, current, "acme/app"); len(got) != 1 {
		t.Errorf("current approval not sent: %v", got)
	}
	if got := Sendable([]Approval{a}, current, "acme/other"); len(got) != 0 {
		t.Errorf("sent for another repository: %v", got)
	}
	changed := append(current, obs("r2", hashB, t0.Add(time.Minute), "Bash(make lint)"))
	if !a.Stale(changed) {
		t.Error("approval of the old content is not stale")
	}
	if got := Sendable([]Approval{a}, changed, "acme/app"); len(got) != 0 {
		t.Errorf("stale approval sent: %v", got)
	}
	repos, _ := View(changed, []Approval{a})
	if len(repos) != 1 || !repos[0].Stale || len(repos[0].Dropped) != 1 || repos[0].Dropped[0].Approved {
		t.Errorf("view = %+v", repos)
	}
}

func TestViewMergesRunnersAndShowsTheMachineLayerPerRunner(t *testing.T) {
	t.Parallel()
	r1 := obs("r1", hashA, t0, "Bash(make lint)", "Bash(curl:*)")
	r1.Machine = Layer{Allow: []string{"Read"}}
	r2 := obs("r2", hashA, t0.Add(time.Minute), "Bash(make lint)", "Bash(curl:*)")
	r2.Approved, r2.Machine = []string{"Bash(npm test)"}, Layer{Allow: []string{"Bash(curl:*)"}}
	a, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash(npm test)"})
	repos, runners := View([]Observation{r1, r2}, []Approval{a})
	if len(repos) != 1 || repos[0].Stale || repos[0].Approval == nil {
		t.Fatalf("repos = %+v", repos)
	}
	want := []DroppedLine{{Line: "Bash(curl:*)", Runners: []string{"r1", "r2"}}, {Line: "Bash(make lint)", Runners: []string{"r1", "r2"}},
		{Line: "Bash(npm test)", Approved: true, Runners: []string{"r2"}}}
	if !slices.EqualFunc(repos[0].Dropped, want, func(x, y DroppedLine) bool {
		return x.Line == y.Line && x.Approved == y.Approved && slices.Equal(x.Runners, y.Runners)
	}) {
		t.Errorf("dropped = %+v", repos[0].Dropped)
	}
	if len(runners) != 2 || !slices.Equal(runners[0].Machine.Allow, []string{"Read"}) || !slices.Equal(runners[1].Machine.Allow, []string{"Bash(curl:*)"}) {
		t.Errorf("runners = %+v", runners)
	}
}

// A runner's report is untrusted data: invalid lines, files and Codex values are left out and counted.
func TestObservationCleanBoundsTheReport(t *testing.T) {
	t.Parallel()
	o := obs("r1", hashA, t0, "Bash(ok)", "Bash(\x1b[31m)", "Bash("+strings.Repeat("x", MaxLineLen)+")")
	o.Files = append(o.Files, File{Path: "../etc/passwd", SHA256: hashB}, File{Path: ".codex/config.toml", SHA256: "zz"})
	o.Repo.CodexSandbox = "full-yolo"
	for i := range MaxLines + 2 {
		o.Machine.Deny = append(o.Machine.Deny, "Bash(d"+strings.Repeat("y", i)+")")
	}
	c, ok := o.Clean()
	if !ok || len(c.Files) != 1 || c.Repo.CodexSandbox != "" || !slices.Equal(c.Dropped, []string{"Bash(ok)"}) ||
		len(c.Machine.Deny) != MaxLines || c.More != 4 {
		t.Errorf("clean = %+v (%v)", c, ok)
	}
	if _, ok := (Observation{ProjectID: "p1", RunnerID: "r1", Repository: "not a repo"}).Clean(); ok {
		t.Error("an observation without a repository is kept")
	}
}

const bearer = "Bash(curl -H 'Authorization: Bearer [redacted]"

// Review (KIN-425): a line masked for a secret (runner or Control Plane redaction) is kept as masked text, shown, and
// never offered for approval: it no longer names the file's line.
func TestSecretLinesAreShownButNeverOffered(t *testing.T) {
	t.Parallel()
	o := obs("r1", hashA, t0, "Bash(make lint)", bearer)
	o.Machine = Layer{Deny: []string{bearer}}
	c, ok := o.Clean()
	if !ok || !slices.Equal(c.Dropped, []string{"Bash(make lint)", bearer}) || !slices.Equal(c.Machine.Deny, []string{bearer}) {
		t.Fatalf("clean = %+v", c)
	}
	if _, err := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{bearer}); err == nil {
		t.Error("a masked line can be approved")
	}
	a := Approval{ProjectID: "p1", Repository: "acme/app", Path: ClaudeSettings, SHA256: hashA, Allow: []string{bearer}}
	if err := a.Offered([]Observation{c}); !errors.Is(err, ErrNotDropped) {
		t.Errorf("masked line offered: %v", err)
	}
	repos, _ := View([]Observation{c}, nil)
	if d := repos[0].Dropped; len(d) != 2 || !d[0].Secret || d[1].Secret { // sorted: "Bash(cu…" first
		t.Errorf("dropped = %+v", d)
	}
}

// Review (KIN-425): only the newest observation of the repository offers lines, not the union over runners.
func TestOnlyTheNewestObservationOffersLines(t *testing.T) {
	t.Parallel()
	seen := []Observation{obs("r1", hashA, t0, "Bash(curl:*)"), obs("r2", hashA, t0.Add(time.Minute), "Bash(make lint)")}
	a, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash(curl:*)"})
	if err := a.Offered(seen); !errors.Is(err, ErrNotDropped) {
		t.Errorf("a line only an older observation reported: %v", err)
	}
	b, _ := NewApproval("p1", "acme/app", ClaudeSettings, hashA, []string{"Bash(make lint)"})
	if err := b.Offered(seen); err != nil {
		t.Errorf("newest line: %v", err)
	}
	older := append(seen, obs("r3", hashB, t0.Add(2*time.Minute), "Bash(make lint)"))
	if err := b.Offered(older); !errors.Is(err, ErrStaleHash) {
		t.Errorf("hash of an older observation: %v", err)
	}
	repos, _ := View(seen, nil)
	if d := repos[0].Dropped; len(d) != 1 || d[0].Line != "Bash(make lint)" {
		t.Errorf("view offers %+v", d)
	}
}
