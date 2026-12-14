package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-368): POST /api/tasks takes a description; files are added to the new task under the limits the form can read
// beforehand. A member of the project reads them, with the headers that keep a file from running as a page; only a manager
// adds or deletes; a stranger sees nothing.
func TestTaskDescriptionAndFilesAPI(t *testing.T) {
	t.Parallel()
	lim := domain.DefaultAttachmentLimits()
	lim.MaxFiles = 2
	do, _, _, _, srv := attachServer(t, lim)
	var l RequestLimitsView
	if c := do("member", "GET", "/api/attachments/limits", "", &l); c != http.StatusOK || !l.Files || l.MaxFiles != 2 ||
		l.MaxDescription != domain.MaxTaskDescription || l.FinishedGraceSec != 3600 || l.FailedGraceSec != 7*24*3600 || l.MaxAgeDays != 30 {
		t.Fatalf("limits %d %+v", c, l)
	}
	create := func(user, description string) (int, DetailView, map[string]string) {
		t.Helper()
		b, _ := json.Marshal(CreateRequest{ProjectID: "p1", Title: "Receipt link", Description: description})
		var raw json.RawMessage
		c := do(user, "POST", "/api/tasks", string(b), &raw)
		var d DetailView
		var e map[string]string
		_ = json.Unmarshal(raw, &d)
		_ = json.Unmarshal(raw, &e)
		return c, d, e
	}
	if c, _, e := create("owner", strings.Repeat("a", domain.MaxTaskDescription+1)); c != http.StatusUnprocessableEntity || e["field"] != "description" {
		t.Fatalf("a long description: %d %v", c, e)
	}
	c, d, _ := create("owner", "Show the **link**.\r\n")
	if c != http.StatusCreated || d.Description != "Show the **link**." || d.Task.State != "CREATED" || d.Planning != nil ||
		!d.CanAddFiles || d.Files == nil || len(d.Files) != 0 {
		t.Fatalf("created %d %+v", c, d)
	}
	files := "/api/tasks/" + d.Task.ID + "/files"
	add := func(user, name string, data []byte) (int, map[string]any) {
		t.Helper()
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = fw.Write(data)
		_ = mw.Close()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+files, &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-User", user)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	c, page := add("owner", "../page.html", []byte("<script>alert(1)</script>"))
	if c != http.StatusCreated || page["name"] != "page.html" || page["kind"] != "text" {
		t.Fatalf("added %d %v", c, page)
	}
	for name, x := range map[string]struct {
		user string
		data []byte
		want int
	}{
		"a member":         {"member", pngBytes, http.StatusForbidden},
		"a stranger":       {"other", pngBytes, http.StatusNotFound},
		"an empty file":    {"owner", nil, http.StatusUnprocessableEntity},
		"a program's file": {"owner", []byte{0x7f, 'E', 'L', 'F', 0, 1}, http.StatusUnsupportedMediaType},
	} {
		if c, out := add(x.user, "x", x.data); c != x.want {
			t.Errorf("%s: %d %v, want %d", name, c, out, x.want)
		}
	}
	if c, _ := add("owner", "shot.png", pngBytes); c != http.StatusCreated {
		t.Fatalf("the second file: %d", c)
	}
	if c, out := add("owner", "third.png", pngBytes); c != http.StatusConflict || out["error"] != domain.AttachmentTooManyFiles {
		t.Fatalf("one too many: %d %v", c, out)
	}

	one := files + "/" + page["id"].(string)
	req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+one, nil)
	req.Header.Set("X-User", "member")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if h := resp.Header; resp.StatusCode != http.StatusOK || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") ||
		h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download %d %v", resp.StatusCode, h)
	}
	if c := do("other", "GET", one, "", nil); c != http.StatusNotFound {
		t.Errorf("a stranger's download: %d", c)
	}
	if c := do("member", "DELETE", one, "", nil); c != http.StatusForbidden {
		t.Errorf("a member's delete: %d", c)
	}
	if c := do("owner", "DELETE", one, "", nil); c != http.StatusNoContent {
		t.Errorf("the owner's delete: %d", c)
	}
	if c := do("member", "GET", one, "", nil); c != http.StatusGone {
		t.Errorf("a deleted file: %d", c)
	}
}
