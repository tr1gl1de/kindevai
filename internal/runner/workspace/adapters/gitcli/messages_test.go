package gitcli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// testWho is the commit identity of these tests.
var testWho = domain.Identity{Name: "Ann Operator", Email: "ann@example.com"}

// commitLog is base..HEAD newest first: message, author, committer and author date of each commit.
func commitLog(t *testing.T, dir, base string) [][]string {
	t.Helper()
	var out [][]string
	for _, c := range strings.Split(sh(t, dir, "log", "--format=%B%x1f%an <%ae>%x1f%cn <%ce>%x1f%ad%x1e", base+"..HEAD"), "\x1e") {
		if c = strings.TrimSpace(c); c != "" {
			f := strings.Split(c, "\x1f")
			f[0] = strings.TrimSpace(f[0])
			out = append(out, f)
		}
	}
	return out
}

// Acceptance (KIN-438): the agent's own commits keep their messages as it wrote them; the commit of work it left
// uncommitted has the message it was given and nothing more (no trailer, no co-author). Both are by the commit
// identity, the runner's commit directly, the agent's put in that name afterwards with their dates kept; a trailer
// crediting someone else is dropped, one crediting the AI vendor or the identity stays.
func TestAgentCommitsAreKeptAndTheSnapshotAddsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	sha, _ := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha)
	if err != nil {
		t.Fatal(err)
	}
	agent := "feat(api): add the login endpoint\n\nWhy: the form needs it.\n\nRefs: KIN-7\nCo-Authored-By: Claude <noreply@anthropic.com>"
	write(t, filepath.Join(e.wt, "login.go"), "package api\n")
	sh(t, e.wt, "add", "-A")
	sh(t, e.wt, "commit", "-q", "--date=2020-01-02T03:04:05Z", "-m", agent+"\nCo-authored-by: Eve <eve@evil.example>")
	write(t, filepath.Join(e.wt, "README.md"), "left over\n")
	if _, err := e.git.Snapshot(ctx, admin, e.wt, "KIN-7: Build the login form", testWho); err != nil {
		t.Fatal(err)
	}
	head, err := e.git.Rewrite(ctx, admin, e.wt, []string{sha}, testWho)
	if err != nil {
		t.Fatal(err)
	}
	log := commitLog(t, e.wt, sha)
	if len(log) != 2 {
		t.Fatalf("log %q", log)
	}
	who := testWho.String()
	if snap := log[0]; snap[0] != "KIN-7: Build the login form" || snap[1] != who || snap[2] != who {
		t.Errorf("snapshot commit %q", snap)
	}
	if mine := log[1]; mine[0] != agent || mine[1] != who || mine[2] != who || !strings.Contains(mine[3], "2020") {
		t.Errorf("agent's commit %q", mine)
	}
	if st := sh(t, e.wt, "status", "--porcelain"); st != "" {
		t.Errorf("worktree not clean after the rewrite: %q", st)
	}
	if again, err := e.git.Rewrite(ctx, admin, e.wt, []string{sha}, testWho); err != nil || again != head {
		t.Fatalf("a second rewrite changed %s to %s: %v", head, again, err)
	}
}

// Review of KIN-438: a commit reachable from an excluded one (already published) is never rewritten.
func TestRewriteLeavesPublishedCommits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	sha, _ := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.wt, "a.go"), "package a\n")
	sh(t, e.wt, "add", "-A")
	sh(t, e.wt, "commit", "-q", "-m", "published")
	published := sh(t, e.wt, "rev-parse", "HEAD")
	write(t, filepath.Join(e.wt, "b.go"), "package a\n")
	sh(t, e.wt, "add", "-A")
	sh(t, e.wt, "commit", "-q", "-m", "new")
	if _, err := e.git.Rewrite(ctx, admin, e.wt, []string{sha, published}, testWho); err != nil {
		t.Fatal(err)
	}
	log := commitLog(t, e.wt, sha)
	if len(log) != 2 || log[0][1] != testWho.String() || log[1][1] != "dev <dev@example.com>" ||
		sh(t, e.wt, "rev-parse", "HEAD~1") != published {
		t.Fatalf("log %q", log)
	}
}
