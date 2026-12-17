package github_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-477: a commit is on a branch when GitHub's comparison of the branch with it finds nothing ahead (behind or
// identical); an unknown commit (404) is not. The answer is asked for without its file list (second page of one).
func TestContainsCommit(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		mu.Unlock()
		_, head, _ := strings.Cut(r.URL.Path, "...")
		switch head {
		case "aaaa":
			_, _ = io.WriteString(w, `{"status":"behind","ahead_by":0,"behind_by":3,"commits":[]}`)
		case "bbbb":
			_, _ = io.WriteString(w, `{"status":"identical","ahead_by":0}`)
		case "cccc":
			_, _ = io.WriteString(w, `{"status":"diverged","ahead_by":2,"behind_by":1}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(srv.Close)
	c := &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
	tok, _ := domain.NewSecret("test-read-token")
	for sha, want := range map[string]bool{"aaaa": true, "bbbb": true, "cccc": false, "dddd": false} {
		got, err := c.ContainsCommit(t.Context(), tok, "acme", "shop", "feature/x", sha)
		if err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", sha, got, err, want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, a := range asked {
		if !strings.HasPrefix(a, "GET /repos/acme/shop/compare/feature/x...") || strings.Contains(a, "%2F") || !strings.HasSuffix(a, "?page=2&per_page=1") {
			t.Fatalf("asked %q", a)
		}
	}
}

// KIN-477 review finding 1: the message of the evidence commit is read from GitHub (git data API: no file list); an
// unknown commit has none.
func TestCommitMessage(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/shop/git/commits/aaaa" {
			_, _ = io.WriteString(w, `{"sha":"aaaa","message":"KIN-12: add the endpoint\n\nbody"}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
	}))
	t.Cleanup(srv.Close)
	c := &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
	tok, _ := domain.NewSecret("test-read-token")
	msg, ok, err := c.CommitMessage(t.Context(), tok, "acme", "shop", "aaaa")
	if err != nil || !ok || msg != "KIN-12: add the endpoint\n\nbody" {
		t.Fatalf("got %q %v %v", msg, ok, err)
	}
	if _, ok, err := c.CommitMessage(t.Context(), tok, "acme", "shop", "bbbb"); err != nil || ok {
		t.Fatalf("unknown: %v %v", ok, err)
	}
}
