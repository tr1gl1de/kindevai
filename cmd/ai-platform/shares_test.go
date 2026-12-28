package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"log/slog"
	"strings"
	"testing"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-133): --artifact-shares (KINDEV_ARTIFACT_SHARES) is on by default.
func TestArtifactSharesFlag(t *testing.T) {
	t.Parallel()
	parse := func(env string, args ...string) (artifactConfig, error) {
		fset := flag.NewFlagSet("t", flag.ContinueOnError)
		f := addArtifactFlags(fset, func(k string) string {
			if k == "KINDEV_ARTIFACT_SHARES" {
				return env
			}
			return ""
		})
		if err := fset.Parse(args); err != nil {
			return artifactConfig{}, err
		}
		return f.config()
	}
	for _, c := range []struct {
		env  string
		args []string
		want bool
	}{
		{"", nil, true},
		{"", []string{"--artifact-shares=false"}, false},
		{"false", nil, false},
		{"0", nil, false},
		{"false", []string{"--artifact-shares=true"}, true},
	} {
		got, err := parse(c.env, c.args...)
		if err != nil || got.Shares != c.want {
			t.Errorf("%q %v: %v %v", c.env, c.args, got.Shares, err)
		}
	}
	if _, err := parse("maybe"); err == nil {
		t.Error("malformed KINDEV_ARTIFACT_SHARES accepted")
	}
}

// AC: links are built on the first --public-url origin, HTTPS (plain HTTP only on a loopback host); none otherwise.
func TestShareLinkBase(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":                                 "",
		"https://cp.example.com/some/path": "https://cp.example.com",
		"https://cp.example.com, https://other.io": "https://cp.example.com",
		"http://cp.example.com":                    "",
		"http://localhost:8080":                    "http://localhost:8080",
		"http://127.0.0.1:8080":                    "http://127.0.0.1:8080",
		"ftp://cp.example.com":                     "",
	} {
		if got := shareLinkBase(in); got != want {
			t.Errorf("shareLinkBase(%q) = %q, want %q", in, got, want)
		}
	}
}

// AC: wired like serve, a link to a stored artifact works for its active creator and dies when the account is
// disabled; the token is stored only as its SHA-256. (The landing page only reads the row, not the file.)
func TestShareLinkWired(t *testing.T) {
	t.Parallel()
	cp, _, _, _ := chatCP(t, t.TempDir())
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	wireArtifacts(cp.wf, cp.inst, artifactConfig{Limits: workflow.DefaultArtifactLimits()}, cp.channel, files, nil)
	ctx := t.Context()
	task, err := cp.wf.CreateTask(ctx, "p1", "Research", "", "owner1")
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("# Research")
	sum := sha256.Sum256(data)
	if _, err := cp.inst.DB.ExecContext(ctx, `INSERT INTO agent_artifacts(id, project_id, task_id, step_id, fence, runner_id, name,
		size, sha256, kind, content_type, created_at) VALUES ('a1', 'p1', ?, 'S1', 1, 'r', 'research.md', ?, ?, 'markdown',
		'text/markdown', '2026-12-07T00:00:00.000000000Z')`, task.ID, len(data), hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if err := wireShares(cp.wf, cp.inst, identitydb.NewUserRepository(cp.inst.DB), nil, true, "https://b.io"); err == nil {
		t.Fatal("wired without the task API's rate limit")
	}
	tasks := &workflowhttp.Handler{Service: cp.wf}
	if err := wireShares(cp.wf, cp.inst, identitydb.NewUserRepository(cp.inst.DB), tasks, true,
		"https://cp.example.com,https://b.io"); err != nil || tasks.ShareLimiter == nil {
		t.Fatalf("wire %v, limiter %v", err, tasks.ShareLimiter)
	}
	_, link, err := cp.wf.CreateShare(ctx, ownerP, task.ID, "a1", 0, true)
	if err != nil || !strings.HasPrefix(link, "https://cp.example.com/s/") {
		t.Fatalf("create %q %v", link, err)
	}
	token := strings.TrimPrefix(link, "https://cp.example.com/s/")
	var stored []byte
	if err := cp.inst.DB.QueryRowContext(ctx, `SELECT token_hash FROM artifact_shares`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if h := sha256.Sum256([]byte(token)); !bytes.Equal(stored, h[:]) {
		t.Fatal("token not stored as its SHA-256")
	}
	if f, err := cp.wf.PeekShare(ctx, token); err != nil || f.Name != "research.md" {
		t.Fatalf("peek %+v %v", f, err)
	}
	if _, err := cp.inst.DB.ExecContext(ctx, `UPDATE users SET disabled_at = 'x' WHERE id = 'owner1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.PeekShare(ctx, token); !errors.Is(err, workflowapp.ErrShareGone) {
		t.Fatalf("disabled creator: %v", err)
	}
}
