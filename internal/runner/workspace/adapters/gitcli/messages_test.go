package gitcli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// Acceptance (KIN-438): the agent's own commits keep their messages exactly as it wrote them; the commit of work it
// left uncommitted has the message it was given and nothing more (no trailer, no co-author), by the runner's
// unchanged committer identity.
func TestAgentCommitsAreKeptAndTheSnapshotAddsNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	sha, _ := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha)
	if err != nil {
		t.Fatal(err)
	}
	agent := "feat(api): add the login endpoint\n\nWhy: the form needs it.\n\nRefs: KIN-7"
	write(t, filepath.Join(e.wt, "login.go"), "package api\n")
	sh(t, e.wt, "add", "-A")
	sh(t, e.wt, "commit", "-q", "-m", agent)
	write(t, filepath.Join(e.wt, "README.md"), "left over\n")
	if _, err := e.git.Snapshot(ctx, admin, e.wt, "KIN-7: Build the login form"); err != nil {
		t.Fatal(err)
	}
	log := strings.Split(sh(t, e.wt, "log", "--format=%B%x1f%an <%ae>%x1f%cn <%ce>%x1e", sha+"..HEAD"), "\x1e")
	if len(log) != 3 { // two commits and the empty rest
		t.Fatalf("log %q", log)
	}
	snap := strings.Split(strings.TrimSpace(log[0]), "\x1f")
	mine := strings.Split(strings.TrimSpace(log[1]), "\x1f")
	if strings.TrimSpace(mine[0]) != agent || mine[1] != "dev <dev@example.com>" {
		t.Errorf("agent's commit rewritten: %q", mine)
	}
	runner := CommitterName + " <" + CommitterEmail + ">"
	if strings.TrimSpace(snap[0]) != "KIN-7: Build the login form" || snap[1] != runner || snap[2] != runner {
		t.Errorf("snapshot commit %q", snap)
	}
}
