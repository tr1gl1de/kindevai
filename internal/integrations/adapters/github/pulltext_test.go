package github_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// onePull is GitHub with one open pull request #1 of feature/t1--s1 into dev, whose title and body can be patched.
type onePull struct {
	mu          sync.Mutex
	title, body string
	patches     int
}

func (f *onePull) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr := map[string]any{"number": 1, "html_url": "https://github.com/acme/api/pull/1", "title": f.title, "body": f.body,
		"base": map[string]any{"ref": "dev"}}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/api/pulls":
		_ = json.NewEncoder(w).Encode([]any{pr})
	case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/api/pulls/1":
		var in map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &in)
		if _, ok := in["base"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.title, f.body, f.patches = in["title"].(string), in["body"].(string), f.patches+1
		_ = json.NewEncoder(w).Encode(pr)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// Review of KIN-438: a fix round's new pull request text replaces the platform's earlier text of the reused pull
// request (its links section kept), but never a text a person edited.
func TestAReusedPullRequestGetsTheNewTextUnlessAPersonEditedIt(t *testing.T) {
	t.Parallel()
	f := &onePull{title: "KIN-7: Form", body: domain.WithSection(domain.SignPullText("KIN-7: Form", "First."), "links")}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
	tok, _ := domain.NewSecret("ghs_tok")
	in := domain.PullRequestInput{Base: "dev", Head: "feature/t1--s1", Title: "KIN-7: Form, fixed",
		Body: domain.SignPullText("KIN-7: Form, fixed", "Second.")}
	pr, err := c.OpenPullRequest(t.Context(), tok, "acme", "api", in)
	if err != nil || !pr.Reused || f.patches != 1 || f.title != "KIN-7: Form, fixed" ||
		!domain.PullTextIsOurs(f.title, f.body) || f.body != domain.UpdatedPullBody(domain.WithSection("x", "links"), in.Body) {
		t.Fatalf("%+v %v: patches %d title %q body %q", pr, err, f.patches, f.title, f.body)
	}
	if _, err := c.OpenPullRequest(t.Context(), tok, "acme", "api", in); err != nil || f.patches != 1 {
		t.Fatalf("an unchanged text was sent again: %v, %d patches", err, f.patches)
	}
	f.body = "A person's description."
	in.Title, in.Body = "KIN-7: third", domain.SignPullText("KIN-7: third", "Third.")
	if _, err := c.OpenPullRequest(t.Context(), tok, "acme", "api", in); err != nil || f.patches != 1 || f.title == "KIN-7: third" {
		t.Fatalf("a person's text was overwritten: %v, %d patches", err, f.patches)
	}
}
