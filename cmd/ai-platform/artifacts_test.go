package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/runnerfiles"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-131): the artifact quota defaults to 2 GiB (flag or environment, 0 = off), the retention to 0 (kept with
// the task).
func TestArtifactFlags(t *testing.T) {
	t.Parallel()
	parse := func(env map[string]string, args ...string) (artifactConfig, error) {
		fset := flag.NewFlagSet("t", flag.ContinueOnError)
		f := addArtifactFlags(fset, func(k string) string { return env[k] })
		if err := fset.Parse(args); err != nil {
			return artifactConfig{}, err
		}
		return f.config()
	}
	for _, c := range []struct {
		env       map[string]string
		args      []string
		quota     int64
		retention time.Duration
	}{
		{nil, nil, 2 << 30, 0},
		{nil, []string{"--artifacts-quota-mb", "0", "--artifacts-retention-days", "30"}, 0, 30 * 24 * time.Hour},
		{map[string]string{"KINDEV_ARTIFACTS_QUOTA_MB": "100", "KINDEV_ARTIFACTS_RETENTION_DAYS": "7"}, nil, 100 << 20, 7 * 24 * time.Hour},
	} {
		got, err := parse(c.env, c.args...)
		if err != nil || got.Limits.Quota != c.quota || got.Retention != c.retention || got.Limits.MaxFiles != 20 {
			t.Errorf("%v %v: %+v %v", c.env, c.args, got, err)
		}
	}
	for _, c := range []struct {
		env  map[string]string
		args []string
	}{
		{nil, []string{"--artifacts-quota-mb", "-1"}},
		{nil, []string{"--artifacts-retention-days", "-1"}},
		{nil, []string{"--artifacts-retention-days", "99999"}},
		{map[string]string{"KINDEV_ARTIFACTS_QUOTA_MB": "lots"}, nil},
	} {
		if _, err := parse(c.env, c.args...); err == nil {
			t.Errorf("%v %v accepted", c.env, c.args)
		}
	}
}

// AC: a chat turn's execution.assign gets the upload token only when sent (never in the command log); the runner
// uploads a file of the turn with it while the turn runs (stored under artifacts/outputs, so export includes it),
// and the token stores nothing once the turn ended (409).
func TestChatTurnUploadsArtifacts(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	cfg := artifactConfig{Limits: workflow.DefaultArtifactLimits()}
	wireArtifacts(cp.wf, cp.inst, cfg, cp.channel, files, nil)
	mux := http.NewServeMux()
	files.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx := t.Context()
	task := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L2", "internal/**"))
	if _, err := cp.wf.PostMessage(ctx, ownerP, task.ID, "Make a research report"); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	if stored := lastAssign(t, cp, runnerID); stored.OutputsToken != "" {
		t.Fatal("the upload token reached the command log")
	}
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(ctx, runnerID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	body, err := cp.channel.Prepare(ctx, runnerID, cmds[len(cmds)-1])
	if err != nil {
		t.Fatal(err)
	}
	var sent protocol.Assign
	if err := json.Unmarshal(body, &sent); err != nil || sent.OutputsToken == "" {
		t.Fatalf("sent %s %v", body, err)
	}
	upload := func(name, data string) (int, protocol.OutputStored) {
		sum := sha256.Sum256([]byte(data))
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+protocol.OutputsPath, strings.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+sent.OutputsToken)
		req.Header.Set(protocol.OutputNameHeader, url.QueryEscape(name))
		req.Header.Set(protocol.OutputSHA256Header, hex.EncodeToString(sum[:]))
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out protocol.OutputStored
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	c, got := upload("research.md", "# Research\n")
	if c != http.StatusCreated || got.Kind != "markdown" || got.Name != "research.md" {
		t.Fatalf("upload %d %+v", c, got)
	}
	if _, err := os.Stat(filepath.Join(cp.inst.Dir.Path(), "artifacts", "outputs", task.ID, got.ID)); err != nil {
		t.Fatalf("not under artifacts/outputs: %v", err)
	}
	// KIN-132: a restarted Control Plane signs with the installation's stored key, so the turn's token stays valid.
	key, err := cp.inst.SealedKey(ctx, RunnerTokenKey)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := runnerfiles.NewSignerKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.VerifyOutputs(sent.OutputsToken); err != nil {
		t.Fatalf("token refused after a restart: %v", err)
	}
	playTurn(t, cp, clk, runnerID, protocol.AgentReport{Session: "sess-1", Result: "Done, see the report."}, time.Second)
	if c, _ := upload("late.md", "late"); c != http.StatusConflict {
		t.Fatalf("after the turn %d", c)
	}
	list, err := cp.wf.TaskArtifacts(ctx, ownerP, task.ID)
	if err != nil || len(list) != 1 || list[0].ID != got.ID {
		t.Fatalf("task artifacts %+v %v", list, err)
	}
}
