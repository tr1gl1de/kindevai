package gitcli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

func digest(s string) domain.FileDigest {
	h := sha256.Sum256([]byte(s))
	return domain.FileDigest{SHA256: hex.EncodeToString(h[:]), Size: int64(len(s))}
}

// AC 5 (KIN-229): the files the work changed against the base are checked against the task's attachments by size
// and SHA-256: a copy is reported by its path (nested ones too); a file only the base has, or one of the same size
// with other bytes, is not.
func TestLeaksFindsCopiesOfAttachmentsInTheWork(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	sha, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	if err != nil {
		t.Fatal(err)
	}
	_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha)
	if err != nil {
		t.Fatal(err)
	}
	secret := "API_KEY=do-not-commit\n"
	write(t, filepath.Join(e.wt, "README.md"), "changed\n")
	if err := os.MkdirAll(filepath.Join(e.wt, "docs", "in"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.wt, "docs", "in", "notes.env"), secret)
	write(t, filepath.Join(e.wt, "same-size.txt"), "API_KEY=do-not-commiX\n")
	head, err := e.git.Snapshot(ctx, admin, e.wt, "work", testWho)
	if err != nil {
		t.Fatal(err)
	}
	files := []domain.FileDigest{digest(secret), digest("be nice\n")} // CLAUDE.md is the base's, unchanged
	got, err := e.git.Leaks(ctx, e.mirror, "dev", head, files)
	if err != nil || len(got) != 1 || got[0] != "docs/in/notes.env" {
		t.Fatalf("leaks %v %v", got, err)
	}
	if got, err := e.git.Leaks(ctx, e.mirror, "dev", head, []domain.FileDigest{digest("other\n")}); err != nil || len(got) != 0 {
		t.Fatalf("no copy: %v %v", got, err)
	}
	if got, err := e.git.Leaks(ctx, e.mirror, "dev", head, nil); err != nil || got != nil {
		t.Fatalf("nothing to check: %v %v", got, err)
	}
	if _, err := e.git.Leaks(ctx, e.mirror, "release", head, files); err == nil {
		t.Fatal("a base the cache does not hold was not refused")
	}
	// Without a common history only what the base's tree does not hold counts: README.md is the base's own.
	other := t.TempDir()
	sh(t, other, "init", "-q", "-b", "x")
	write(t, filepath.Join(other, "README.md"), "hello\n")
	write(t, filepath.Join(other, "leak.env"), secret)
	sh(t, other, "add", "-A")
	sh(t, other, "commit", "-q", "-m", "unrelated")
	sh(t, e.mirror, "fetch", "-q", other, "+refs/heads/x:refs/heads/x")
	unrelated := sh(t, other, "rev-parse", "HEAD")
	got, err = e.git.Leaks(ctx, e.mirror, "dev", unrelated, []domain.FileDigest{digest(secret), digest("hello\n")})
	if err != nil || len(got) != 1 || got[0] != "leak.env" {
		t.Fatalf("unrelated history: %v %v", got, err)
	}
	for _, bad := range [][2]string{{"-x", head}, {"dev", "HEAD"}} {
		if _, err := e.git.Leaks(ctx, e.mirror, bad[0], bad[1], files); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}
