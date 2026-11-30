package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-123): the attachment quota defaults to 2 GiB and is set by flag or environment; 0 turns uploads off.
func TestAttachmentQuotaFlag(t *testing.T) {
	t.Parallel()
	parse := func(env map[string]string, args ...string) (int64, error) {
		fset := flag.NewFlagSet("t", flag.ContinueOnError)
		f := addAttachmentFlags(fset, func(k string) string { return env[k] })
		if err := fset.Parse(args); err != nil {
			return 0, err
		}
		l, err := f.limits()
		return l.Quota, err
	}
	for _, c := range []struct {
		env  map[string]string
		args []string
		want int64
	}{
		{nil, nil, 2 << 30},
		{nil, []string{"--attachments-quota-mb", "512"}, 512 << 20},
		{nil, []string{"--attachments-quota-mb", "0"}, 0},
		{map[string]string{"KINDEV_ATTACHMENTS_QUOTA_MB": "100"}, nil, 100 << 20},
	} {
		if q, err := parse(c.env, c.args...); err != nil || q != c.want {
			t.Errorf("%v %v: %d %v", c.env, c.args, q, err)
		}
	}
	for _, c := range []struct {
		env  map[string]string
		args []string
	}{
		{nil, []string{"--attachments-quota-mb", "-1"}},
		{nil, []string{"--attachments-quota-mb", "99999999999"}},
		{map[string]string{"KINDEV_ATTACHMENTS_QUOTA_MB": "lots"}, nil},
	} {
		if _, err := parse(c.env, c.args...); err == nil {
			t.Errorf("%v %v accepted", c.env, c.args)
		}
	}
}

// AC (KIN-124): a chat turn's execution.assign lists the message's attachments without a token in the command log;
// the token is added right before sending, opens exactly that attachment for that runner while the attempt is
// current, and nothing once the turn ended.
func TestChatTurnDeliversAttachmentsToTheRunner(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	files, err := wireAttachments(cp.wf, cp.inst, workflow.DefaultAttachmentLimits(), cp.channel, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	files.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx := t.Context()
	task := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L2", "internal/**"))
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 100)...)
	att, err := cp.wf.UploadAttachment(ctx, ownerP, task.ID, "screen.png", bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.PostMessage(ctx, ownerP, task.ID, "What about this screen?", att.ID); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	stored := lastAssign(t, cp, runnerID)
	if len(stored.Attachments) != 1 || stored.Attachments[0].ID != att.ID || stored.Attachments[0].SHA256 != att.SHA256 ||
		stored.Attachments[0].Kind != "image" || stored.Attachments[0].Token != "" {
		t.Fatalf("stored assign attachments %+v", stored.Attachments)
	}
	if !strings.Contains(stored.Prompt, "attached 1 file") {
		t.Fatal("the prompt does not mention the attachment")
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
	if err := json.Unmarshal(body, &sent); err != nil || sent.Attachments[0].Token == "" {
		t.Fatalf("sent %s %v", body, err)
	}
	get := func(id, tok string) (int, []byte) {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+protocol.AttachmentPath+id, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	if c, b := get(att.ID, sent.Attachments[0].Token); c != http.StatusOK || !bytes.Equal(b, png) {
		t.Fatalf("download %d %d bytes", c, len(b))
	}
	playTurn(t, cp, clk, runnerID, protocol.AgentReport{Session: "sess-1", Result: "Looks fine."}, time.Second)
	if c, _ := get(att.ID, sent.Attachments[0].Token); c != http.StatusGone {
		t.Fatalf("after the turn %d", c)
	}
}

// AC (review): only a CLI turn carries attachments; a mock agent's assignment never does.
func TestMockAssignmentHasNoAttachments(t *testing.T) {
	t.Parallel()
	files := []workflow.Attachment{{ID: "a1", Name: "x.png", Size: 1, SHA256: strings.Repeat("a", 64), Kind: workflow.AttachmentImage}}
	if b := assignBody(workflowapp.Assignment{StepID: "s", Fence: 1, Agent: workflowapp.AgentMock, Attachments: files}); b.Attachments != nil {
		t.Fatalf("mock %+v", b.Attachments)
	}
	if b := assignBody(workflowapp.Assignment{StepID: "s", Fence: 1, Agent: "claude", Attachments: files}); len(b.Attachments) != 1 ||
		b.Attachments[0].Token != "" {
		t.Fatalf("cli %+v", b.Attachments)
	}
}
