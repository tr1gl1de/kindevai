package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// The mark that lets the release pull request be created opens nothing else towards main/master: every other write
// is refused with it as without it (KIN-292).
func TestTheReleaseMarkAllowsOnlyCreatingThatPullRequest(t *testing.T) {
	t.Parallel()
	sent := 0
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		sent++
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: Guard{Next: srv.Client().Transport}}
	do := func(ctx context.Context, method, path, body string) error {
		r, err := http.NewRequestWithContext(ctx, method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res, err := hc.Do(r)
		if err == nil {
			_ = res.Body.Close()
		}
		return err
	}
	marked, err := allowRelease(t.Context(), "acme", "api", "dev", "main")
	if err != nil {
		t.Fatal(err)
	}
	const create = `{"head":"dev","base":"main"}`
	if err := do(marked, "POST", "/repos/acme/api/pulls", create); err != nil || sent != 1 {
		t.Fatalf("the release pull request: %v, sent %d", err, sent)
	}
	for _, x := range [][3]string{
		{"POST", "/repos/acme/other/pulls", create},
		{"POST", "/repos/acme/api/pulls", `{"head":"feature/x","base":"main"}`},
		{"POST", "/repos/acme/api/pulls", `{"head":"evil:dev","base":"main"}`},
		{"POST", "/repos/acme/api/pulls", `{"head":"dev","base":"master"}`},
		{"POST", "/repos/acme/api/pulls", `{"head":"dev","base":"refs/heads/main"}`},
		{"PATCH", "/repos/acme/api/pulls/9", `{"base":"main"}`},
		{"PUT", "/repos/acme/api/pulls/9/merge", `{"sha":"abc"}`},
		{"POST", "/repos/acme/api/merges", `{"base":"main","head":"dev"}`},
		{"POST", "/repos/acme/api/git/refs", `{"ref":"refs/heads/main","sha":"abc"}`},
		{"PATCH", "/repos/acme/api/git/refs/heads/main", `{"sha":"abc"}`},
		{"DELETE", "/repos/acme/api/git/refs/heads/main", ``},
		{"PUT", "/repos/acme/api/contents/a", `{"branch":"main"}`},
		{"PUT", "/repos/acme/api/branches/main/protection", `{}`},
		{"POST", "/graphql", `{"query":"mutation { enablePullRequestAutoMerge }"}`},
	} {
		if err := do(marked, x[0], x[1], x[2]); !errors.Is(err, domain.ErrProtectedBranch) {
			t.Errorf("%v = %v, want refused", x, err)
		}
	}
	if err := do(t.Context(), "POST", "/repos/acme/api/pulls", create); !errors.Is(err, domain.ErrProtectedBranch) {
		t.Errorf("without the mark: %v", err)
	}
	if sent != 1 {
		t.Errorf("%d requests left the process", sent)
	}
	for _, x := range [][2]string{{"main", "master"}, {"dev", "release"}, {"", "main"}} {
		if _, err := allowRelease(t.Context(), "acme", "api", x[0], x[1]); !errors.Is(err, domain.ErrProtectedBranch) {
			t.Errorf("mark %v: %v", x, err)
		}
	}
}

// releaseGitHub is acme/api with dev ahead of main.
type releaseGitHub struct {
	mu       sync.Mutex
	def      string
	branches []string
	ahead    int
	pr       map[string]any // the open pull request
	writes   []string
}

func (f *releaseGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	reply := func(code int, v any) { w.WriteHeader(code); _ = json.NewEncoder(w).Encode(v) }
	path := strings.TrimPrefix(r.URL.Path, "/repos/acme/api")
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+path)
	}
	switch {
	case r.Method == "GET" && path == "":
		reply(200, map[string]any{"default_branch": f.def})
	case r.Method == "GET" && strings.HasPrefix(path, "/branches/"):
		if !slices.Contains(f.branches, strings.TrimPrefix(path, "/branches/")) {
			reply(404, map[string]any{})
			return
		}
		reply(200, map[string]any{})
	case r.Method == "GET" && strings.HasPrefix(path, "/compare/"):
		commits := []any{}
		for i := 0; i < 100 && (r.URL.Query().Get("page") == "1" && i < f.ahead || r.URL.Query().Get("page") == "2" && i+100 < f.ahead); i++ {
			commits = append(commits, map[string]any{"sha": "c" + r.URL.Query().Get("page")})
		}
		reply(200, map[string]any{"ahead_by": f.ahead, "commits": commits})
	case r.Method == "GET" && path == "/pulls":
		if f.pr == nil || r.URL.Query().Get("head") != "acme:dev" {
			reply(200, []any{})
			return
		}
		reply(200, []any{f.pr})
	case r.Method == "GET" && path == "/pulls/9":
		reply(200, f.pr)
	case r.Method == "POST" && path == "/pulls":
		f.pr = map[string]any{"number": 9, "html_url": "u9", "title": in["title"], "body": in["body"], "base": map[string]any{"ref": in["base"]}}
		reply(201, f.pr)
	case r.Method == "PATCH" && path == "/pulls/9":
		if len(in) != 2 {
			reply(422, map[string]any{})
			return
		}
		f.pr["title"], f.pr["body"] = in["title"], in["body"]
		reply(200, f.pr)
	default:
		reply(404, map[string]any{})
	}
}

func TestOneReleasePullRequestIsKeptUpToDate(t *testing.T) {
	t.Parallel()
	f := &releaseGitHub{def: "dev", branches: []string{"master"}, ahead: 130}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	ctx := t.Context()
	tok, err := domain.NewSecret("ghs_tok")
	if err != nil {
		t.Fatal(err)
	}
	u, err := c.Unreleased(ctx, tok, "acme", "api", "dev")
	if err != nil || u.Base != "master" || u.Ahead != 130 || len(u.Commits) != 130 {
		t.Fatalf("%+v %v", u, err)
	}
	in := domain.PullRequestInput{Head: "dev", Base: u.Base, Title: "Release", Body: domain.SignReleaseText("Release", "one")}
	if pr, err := c.SaveReleasePullRequest(ctx, tok, "acme", "api", in); err != nil || pr.Number != 9 || pr.Reused {
		t.Fatalf("opened %+v %v", pr, err)
	}
	for range 2 { // a redelivery writes nothing
		if pr, err := c.SaveReleasePullRequest(ctx, tok, "acme", "api", in); err != nil || !pr.Reused {
			t.Fatalf("reused %+v %v", pr, err)
		}
	}
	in.Body = domain.SignReleaseText("Release", "two")
	if _, err := c.SaveReleasePullRequest(ctx, tok, "acme", "api", in); err != nil || f.pr["body"] != in.Body {
		t.Fatalf("updated %v %v", f.pr, err)
	}
	ours := f.pr["body"].(string)
	in.Body = domain.SignReleaseText("Release", "three")
	for name, edit := range map[string][2]string{
		"own words":           {"Release", "a person's own words"},
		"edited, marker kept": {"Release", "note: wait for QA\n" + ours},
		"after the marker":    {"Release", ours + "\nnote: wait for QA"},
		"title only":          {"Release 2.0", ours},
	} {
		f.pr["title"], f.pr["body"] = edit[0], edit[1]
		if pr, err := c.SaveReleasePullRequest(ctx, tok, "acme", "api", in); err != nil || pr.Number != 9 ||
			f.pr["title"] != edit[0] || f.pr["body"] != edit[1] {
			t.Fatalf("%s: %v %v", name, f.pr, err)
		}
	}
	if !slices.Equal(f.writes, []string{"POST /pulls", "PATCH /pulls/9"}) {
		t.Errorf("writes %v", f.writes)
	}
	f.branches = nil
	if _, err := c.Unreleased(ctx, tok, "acme", "api", "dev"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("no main or master: %v", err)
	}
}
