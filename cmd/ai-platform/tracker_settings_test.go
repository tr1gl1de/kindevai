package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type trackerBody struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	Version  int64  `json:"version"`
	Columns  []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Category string `json:"category"`
	} `json:"columns"`
}

// KIN-248: a new project starts on the built-in board with the default columns; linking a YouTrack project makes
// YouTrack its tracker; the switch is refused while an agent task is active (real server, SQLite and wiring).
func TestNewProjectUsesTheBuiltInBoardUntilYouTrackIsLinked(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	base, stop := startServe(t, dataDir)
	defer stop()
	tok, _ := os.ReadFile(filepath.Join(dataDir, "secrets", "setup-token"))
	client := newClient(t)
	do := func(method, path, body string, want int, out any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, resp.StatusCode, b, want)
		}
		if out != nil {
			if err := json.Unmarshal(b, out); err != nil {
				t.Fatalf("%s: %v", b, err)
			}
		}
	}
	do("POST", "/api/setup", `{"token":"`+strings.TrimSpace(string(tok))+
		`","login":"owner","password":"correct horse battery","platformName":"Acme"}`, 201, nil)
	do("POST", "/api/auth/login", `{"login":"owner","password":"correct horse battery"}`, 200, nil)
	var p struct {
		ID string `json:"id"`
	}
	do("POST", "/api/projects", `{"name":"Web","slug":"web"}`, 201, &p)
	path := "/api/projects/" + p.ID

	var s trackerBody
	do("GET", path+"/tracker", "", 200, &s)
	var cats []string
	for _, c := range s.Columns {
		cats = append(cats, c.Category)
	}
	if s.Provider != "local" || s.Key != "WEB" || strings.Join(cats, ",") != "backlog,todo,in_progress,review,blocked,done" {
		t.Fatalf("new project's tracker = %+v", s)
	}

	var created struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	do("POST", "/api/tasks", `{"projectId":"`+p.ID+`","title":"Fix the form"}`, 201, &created)
	var refused struct {
		Error string `json:"error"`
	}
	do("PUT", path+"/integrations/youtrack", `{"shortName":"WEB"}`, 409, &refused)
	if refused.Error != "active_tasks" {
		t.Fatalf("link with an active task = %q", refused.Error)
	}
	do("POST", "/api/tasks/"+created.Task.ID+"/cancel", `{"reason":"not needed"}`, 200, nil)
	// KIN-452: the active task above was refused before the step-up; linking itself needs one.
	do("PUT", path+"/integrations/youtrack", `{"shortName":"WEB"}`, 403, nil)
	do("POST", "/api/auth/step-up", `{"method":"password","scope":"youtrack_bind:`+p.ID+`","password":"correct horse battery"}`, 200, nil)
	do("PUT", path+"/integrations/youtrack", `{"shortName":"WEB"}`, 200, nil)
	do("GET", path+"/tracker", "", 200, &s)
	if s.Provider != "youtrack" {
		t.Fatalf("after linking: %+v", s)
	}

	// KIN-253: and both ways again. The board of the YouTrack project refuses cards and keeps the ones it has; back on
	// the built-in board the YouTrack link stays, so the switch to YouTrack needs no new link.
	use := func(provider string) {
		t.Helper()
		do("GET", path+"/tracker", "", 200, &s)
		columns, _ := json.Marshal(s.Columns)
		do("PUT", path+"/tracker", fmt.Sprintf(`{"version":%d,"provider":%q,"key":%q,"columns":%s}`, s.Version, provider, s.Key, columns), 200, &s)
		if s.Provider != provider {
			t.Fatalf("switch to %s: %+v", provider, s)
		}
	}
	do("POST", path+"/issues", `{"title":"Refused"}`, 409, &refused)
	if refused.Error != "not_local_tracker" {
		t.Fatalf("a card in an archive = %q", refused.Error)
	}
	use("local")
	do("POST", path+"/issues", `{"title":"Kept"}`, 201, nil)
	use("youtrack")
	do("PATCH", "/api/issues/WEB-2", `{"version":1,"title":"Changed"}`, 409, &refused)
	var board struct {
		Provider string `json:"provider"`
		Issues   []struct {
			Title string `json:"title"`
		} `json:"issues"`
	}
	do("GET", path+"/board", "", 200, &board)
	if board.Provider != "youtrack" || len(board.Issues) != 2 || board.Issues[0].Title != "Kept" ||
		board.Issues[1].Title != "Fix the form" { // the cancelled task's card stays too (KIN-296)
		t.Fatalf("archive = %+v", board)
	}
	use("local")
	do("PATCH", "/api/issues/WEB-2", `{"version":1,"title":"Changed"}`, 200, nil)
}
