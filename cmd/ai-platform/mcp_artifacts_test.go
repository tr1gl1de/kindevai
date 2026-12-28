package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	artifactops "github.com/tr1gl1de/kindevai/internal/operations/adapters/artifacts"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-706: an external agent lists and gets the files agents returned, on the served Control Plane with real tokens.

// putArtifact stores a file as an agent's attempt would have left it: a task's, or with task "" the project's.
func (s *secServer) putArtifact(t *testing.T, project, task, name string, data []byte) workflow.Artifact {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(s.dir, "db", "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	ct, kind, err := workflow.SniffArtifact(name, data[:min(len(data), 512)], len(data) <= 512)
	if err != nil {
		t.Fatal(err)
	}
	a := workflow.Artifact{ID: rand.Text(), ProjectID: project, TaskID: task, StepID: "step-" + rand.Text(), Fence: 1, RunnerID: "r1",
		Name: name, Kind: kind, ContentType: ct, CreatedAt: time.Now().UTC()}
	files := attachfs.Store{Root: filepath.Join(s.dir, filepath.FromSlash(ArtifactsDir))}
	if a.Size, a.SHA256, err = files.Write(t.Context(), a.Dir(), a.ID, bytes.NewReader(data), 50<<20); err != nil {
		t.Fatal(err)
	}
	if err := workflowdb.New(d).CreateArtifact(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

// fetch downloads a file with the client's token.
func (c *mcpClient) fetch(method, path string, headers map[string]string) (*http.Response, []byte) {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.base+"/mcp/artifacts/"+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := mcpHTTP.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp, body
}

// readAll joins the parts of a file.
func (c *mcpClient) readAll(id string) (string, int) {
	c.t.Helper()
	var text strings.Builder
	args := map[string]any{"id": id}
	for n := 1; ; n++ {
		part := c.must("read_artifact", args)
		text.WriteString(part["text"].(string))
		next, more := part["next"]
		if !more {
			return text.String(), n
		}
		if n > 25 {
			c.t.Fatal("the parts do not end")
		}
		args["offset"] = next
	}
}

type artifactsEnv struct {
	*secServer
	shop, secret, task, hidden string
	memberID                   string
	mia                        *secClient
}

func newArtifactsEnv(t *testing.T) artifactsEnv {
	t.Helper()
	s := startSecServer(t, false)
	e := artifactsEnv{secServer: s}
	made := func(path string, body map[string]string) map[string]any {
		t.Helper()
		return s.owner.must(201, "POST", path, body).body
	}
	e.shop = made("/api/projects", map[string]string{"name": "Shop", "slug": "shop"})["id"].(string)
	e.secret = made("/api/projects", map[string]string{"name": "Secret", "slug": "secret"})["id"].(string)
	e.task = made("/api/tasks", map[string]string{"projectId": e.shop, "title": "Cart"})["task"].(map[string]any)["id"].(string)
	e.hidden = made("/api/tasks", map[string]string{"projectId": e.secret, "title": "Hidden"})["task"].(map[string]any)["id"].(string)
	e.memberID, e.mia = s.user(t, "mia")
	e.role(t, "member")
	return e
}

func (e artifactsEnv) role(t *testing.T, role string) {
	t.Helper()
	e.owner.must(200, "PUT", "/api/projects/"+e.shop+"/members/mia", map[string]string{"role": role})
}

// AC: a read token gets the list and the content of its own projects only; outside the scope, unknown, revoked and
// expired are refused without details.
func TestMCPArtifactsStayInTheTokensProjects(t *testing.T) {
	t.Parallel()
	e := newArtifactsEnv(t)
	report := e.putArtifact(t, e.shop, "", "logic.md", []byte("# Logic\n"))
	patch := e.putArtifact(t, e.shop, e.task, "notes.txt", []byte("cart notes"))
	otherReport := e.putArtifact(t, e.secret, "", "secret.md", []byte("# Secret\n"))
	otherPatch := e.putArtifact(t, e.secret, e.hidden, "hidden.txt", []byte("hidden"))
	read, id := newToken(t, e.secServer, e.owner, secOwnerPass, "read", e.shop)

	files := read.must("list_artifacts", map[string]any{"projectId": e.shop})
	if got := list(files["artifacts"]); len(got) != 1 || got[0]["id"] != report.ID || got[0]["name"] != "logic.md" ||
		got[0]["kind"] != "markdown" || got[0]["sha256"] != report.SHA256 || got[0]["readable"] != true {
		t.Fatalf("project files %v", files)
	}
	files = read.must("list_artifacts", map[string]any{"projectId": e.shop, "taskId": e.task})
	if got := list(files["artifacts"]); len(got) != 1 || got[0]["id"] != patch.ID || got[0]["taskId"] != e.task {
		t.Fatalf("task files %v", files)
	}
	for _, a := range []workflow.Artifact{report, patch} {
		if text, _ := read.readAll(a.ID); int64(len(text)) != a.Size {
			t.Errorf("%s: %q", a.Name, text)
		}
		if resp, body := read.fetch("GET", a.ID, nil); resp.StatusCode != 200 || int64(len(body)) != a.Size {
			t.Errorf("GET %s = %d %q", a.Name, resp.StatusCode, body)
		}
	}

	for _, args := range []map[string]any{{"projectId": e.secret}, {"projectId": e.secret, "taskId": e.hidden},
		{"projectId": e.shop, "taskId": e.hidden}, {"projectId": e.shop, "taskId": "nope"}, {"projectId": "nope"}} {
		if _, msg := read.call("list_artifacts", args); msg != "not found" {
			t.Errorf("list %v: %q", args, msg)
		}
	}
	var bodies []string
	for _, id := range []string{otherReport.ID, otherPatch.ID, "nope"} {
		if _, msg := read.call("read_artifact", map[string]any{"id": id}); msg != "not found" {
			t.Errorf("read %s: %q", id, msg)
		}
		resp, body := read.fetch("GET", id, nil)
		if resp.StatusCode != 404 {
			t.Errorf("GET %s = %d", id, resp.StatusCode)
		}
		bodies = append(bodies, string(body))
	}
	if len(slices.Compact(bodies)) != 1 {
		t.Errorf("a file outside the scope is told from none: %q", bodies)
	}

	refused := func(what string, c *mcpClient) {
		t.Helper()
		if resp, body := c.fetch("GET", report.ID, nil); resp.StatusCode != 401 || len(body) != 0 {
			t.Errorf("%s = %d %q, want a bare 401", what, resp.StatusCode, body)
		}
		if code, _, body := c.post(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil); code != 401 || body != "" {
			t.Errorf("%s: call = %d %q", what, code, body)
		}
	}
	refused("no token", &mcpClient{t: t, base: e.base})
	refused("unknown token", &mcpClient{t: t, base: e.base, token: "kmcp_" + strings.Repeat("A", 43)})
	old, oldID := newToken(t, e.secServer, e.owner, secOwnerPass, "read")
	d, err := db.Open(t.Context(), filepath.Join(e.dir, "db", "platform.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.ExecContext(t.Context(), "UPDATE mcp_tokens SET expires_at = '2020-01-01T00:00:00Z' WHERE id = ?", oldID); err != nil {
		t.Fatal(err)
	}
	refused("expired token", old)
	e.owner.must(204, "DELETE", "/api/mcp/tokens/"+id, nil)
	refused("revoked token", read)
	// A browser's session opens nothing here.
	if r := e.owner.call("GET", "/mcp/artifacts/"+report.ID, nil); r.code != 401 {
		t.Errorf("session = %d", r.code)
	}
}

// AC: a long Markdown file is read in parts without a loss; a binary one goes over HTTP only, as an attachment.
func TestMCPReadsLongTextInParts(t *testing.T) {
	t.Parallel()
	e := newArtifactsEnv(t)
	read, _ := newToken(t, e.secServer, e.owner, secOwnerPass, "read")
	var b strings.Builder
	b.WriteString("# Бизнес-логика\r\n\r\n")
	for i := 0; b.Len() < 60_000; i++ {
		fmt.Fprintf(&b, "%d. Корзина <b>&</b> \"заказ\" 🛒\n\n\t  | a | b |\n", i)
	}
	b.WriteString(strings.Repeat("я", 9000) + strings.Repeat(" word", 3000) + "\n\nend without a newline")
	long := e.putArtifact(t, e.shop, "", "logic.md", []byte(b.String()))
	got, parts := read.readAll(long.ID)
	if got != b.String() || parts < 5 {
		t.Fatalf("%d parts, %d bytes of %d, equal %v", parts, len(got), b.Len(), got == b.String())
	}
	for _, offset := range []int{-1, 3, b.Len() + 1} { // 3 is inside a letter
		if _, msg := read.call("read_artifact", map[string]any{"id": long.ID, "offset": offset}); !strings.Contains(msg, "offset") {
			t.Errorf("offset %d: %q", offset, msg)
		}
	}

	exe := e.putArtifact(t, e.shop, "", "tool.bin", []byte("MZ\x90\x00binary"))
	page := e.putArtifact(t, e.shop, "", "page.html", []byte("<script>x</script>"))
	huge := e.putArtifact(t, e.shop, "", "huge.md", bytes.Repeat([]byte("line\n"), artifactops.MaxText/5+1))
	for _, a := range []workflow.Artifact{exe, huge} {
		if _, msg := read.call("read_artifact", map[string]any{"id": a.ID}); !strings.Contains(msg, "/artifacts/"+a.ID) {
			t.Errorf("%s read as text: %q", a.Name, msg)
		}
	}
	for _, a := range []workflow.Artifact{exe, page, huge} {
		resp, body := read.fetch("GET", a.ID+"?inline=1", nil)
		h := resp.Header
		if resp.StatusCode != 200 || int64(len(body)) != a.Size || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment;") ||
			!strings.Contains(h.Get("Content-Disposition"), a.Name) || h.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s = %d, %d bytes, %v", a.Name, resp.StatusCode, len(body), h)
		}
	}
	if resp, body := read.fetch("GET", exe.ID, map[string]string{"Range": "bytes=4-"}); resp.StatusCode != 206 || string(body) != "binary" {
		t.Errorf("range = %d %q", resp.StatusCode, body)
	}
	if resp, body := read.fetch("HEAD", exe.ID, nil); resp.StatusCode != 200 || len(body) != 0 || resp.ContentLength != exe.Size {
		t.Errorf("HEAD = %d, %d", resp.StatusCode, resp.ContentLength)
	}
	if resp, _ := read.fetch("DELETE", exe.ID, nil); resp.StatusCode != 405 {
		t.Errorf("DELETE = %d", resp.StatusCode)
	}
	if resp, _ := read.fetch("GET", exe.ID, map[string]string{"Origin": "https://evil.example"}); resp.StatusCode != 403 {
		t.Errorf("foreign origin = %d", resp.StatusCode)
	}

	// Pages: newest first, each file once.
	var seen []string
	args := map[string]any{"projectId": e.shop, "limit": 3}
	for range 3 {
		out := read.must("list_artifacts", args)
		seen = append(seen, mcpIDs(out["artifacts"])...)
		if out["nextCursor"] == nil {
			break
		}
		args["cursor"] = out["nextCursor"]
	}
	if want := []string{huge.ID, page.ID, exe.ID, long.ID}; !slices.Equal(seen, want) {
		t.Errorf("pages %v, want %v", seen, want)
	}
}

// AC: the rights are the owner's of the moment: a project's files need CanManageAI, a task's a membership.
func TestMCPArtifactsFollowTheOwnersRights(t *testing.T) {
	t.Parallel()
	e := newArtifactsEnv(t)
	report := e.putArtifact(t, e.shop, "", "logic.md", []byte("# Logic\n"))
	notes := e.putArtifact(t, e.shop, e.task, "notes.txt", []byte("cart notes"))
	mia, _ := newToken(t, e.secServer, e.mia, secUserPass, "read")
	// allowed checks every way to the project's and the task's file.
	allowed := func(when string, project, task bool) {
		t.Helper()
		for _, c := range []struct {
			a    workflow.Artifact
			args map[string]any
			want bool
		}{{report, map[string]any{"projectId": e.shop}, project}, {notes, map[string]any{"projectId": e.shop, "taskId": e.task}, task}} {
			_, listed := mia.call("list_artifacts", c.args)
			_, read := mia.call("read_artifact", map[string]any{"id": c.a.ID})
			resp, _ := mia.fetch("GET", c.a.ID, nil)
			msg, code := "not found", 404
			if c.want {
				msg, code = "", 200
			}
			if listed != msg || read != msg || resp.StatusCode != code {
				t.Errorf("%s, %s: list %q, read %q, GET %d", when, c.a.Name, listed, read, resp.StatusCode)
			}
		}
	}
	allowed("a member", false, true)
	e.role(t, "project_admin")
	allowed("an admin", true, true)
	e.role(t, "member")
	allowed("a member again", false, true)
	e.owner.must(204, "DELETE", "/api/projects/"+e.shop+"/members/mia", nil)
	allowed("no member", false, false)
}

// AC: secrets are masked also where a part ends, and a download or a reading is audited once, by the token's name.
func TestMCPArtifactsAreMaskedAndAudited(t *testing.T) {
	t.Parallel()
	const leaked = "ghp_abcdefghij1234567890ABCDEFGHIJ123456"
	e := newArtifactsEnv(t)
	read, _ := newToken(t, e.secServer, e.owner, secOwnerPass, "read")
	// Secrets around the border of two parts; the second is one key over many lines, which a part alone would not show.
	const keyLine = "bm90IGEgcmVhbCBrZXkgYXQgYWxs\n"
	text := strings.Repeat("a", 6980) + strings.Repeat(" "+leaked, 50) + "\n" + strings.Repeat("words\n", 900) +
		"-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat(keyLine, 600) + "-----END " + "PRIVATE KEY-----\n" +
		strings.Repeat("the rest\n", 1000)
	report := e.putArtifact(t, e.shop, "", "keys.md", []byte(text))
	got, parts := read.readAll(report.ID)
	if strings.Contains(got, "ghp_") || strings.Contains(got, strings.TrimSpace(keyLine)) || !strings.HasSuffix(got, "the rest\n") || got != redact.Outbound(text) || parts < 2 {
		t.Fatalf("%d parts, %d bytes: %.200q", parts, len(got), got[6900:])
	}
	downloads := func() int {
		t.Helper()
		log := e.owner.must(200, "GET", "/api/audit?kind=artifact.downloaded", nil).raw
		n := len(regexp.MustCompile(`"kind":"artifact.downloaded"`).FindAllString(log, -1))
		if n > 0 && (!strings.Contains(log, `"client":"laptop read"`) || !strings.Contains(log, report.ID)) {
			t.Fatalf("the audit does not name the token and the file: %s", log)
		}
		return n
	}
	if n := downloads(); n != 1 {
		t.Fatalf("a file read in %d parts: %d entries", parts, n)
	}
	if resp, _ := read.fetch("GET", report.ID, nil); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if n := downloads(); n != 2 {
		t.Fatalf("after a download: %d entries", n)
	}
	// Neither a refusal nor a HEAD is a download.
	read.fetch("HEAD", report.ID, nil)
	read.fetch("GET", "nope", nil)
	if n := downloads(); n != 2 {
		t.Fatalf("after no download: %d entries", n)
	}
	// The panel's own download of the same file is another one.
	e.owner.must(200, "GET", "/api/projects/"+e.shop+"/files/"+report.ID, nil)
	if n := downloads(); n != 3 {
		t.Fatalf("after the panel's download: %d entries", n)
	}
	if calls := e.owner.must(200, "GET", "/api/audit?kind=mcp.tool_called", nil).raw; !strings.Contains(calls, "read_artifact") ||
		!strings.Contains(calls, `"outcome":"refused"`) {
		t.Fatalf("calls %s", calls)
	}
}

// The panel's own runs are not offered the files, nor their download.
func TestRunsAreNotOfferedTheFiles(t *testing.T) {
	t.Parallel()
	for _, name := range []string{artifactops.List, artifactops.Read} {
		if orchdomain.ToolAllowed(name) || slices.Contains(orchdomain.ToolNames(), name) || slices.Contains(agentToolNames, name) {
			t.Errorf("%s is offered to a run", name)
		}
	}
}
