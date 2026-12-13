package github_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// refServer is GitHub's reference API over a set of branches: creating one that exists answers 422, as GitHub does.
type refServer struct {
	mu     sync.Mutex
	def    string
	refs   map[string]string // branch -> commit
	refuse int               // the answer to a creation, when set
	writes []string
}

func (s *refServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	const repo = "/repos/acme/api"
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		s.writes = append(s.writes, r.Method+" "+r.URL.Path+" "+string(b))
		var in struct{ Ref, SHA string }
		_ = json.Unmarshal(b, &in)
		name := strings.TrimPrefix(in.Ref, "refs/heads/")
		switch {
		case r.Method != http.MethodPost || r.URL.Path != repo+"/git/refs":
			w.WriteHeader(http.StatusTeapot)
		case s.refuse != 0:
			w.WriteHeader(s.refuse)
			_, _ = io.WriteString(w, `{"message":"Repository rule violations found"}`)
		case s.refs[name] != "":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"message":"Reference already exists"}`)
		default:
			s.refs[name] = in.SHA
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{}`)
		}
		return
	}
	if r.URL.Path == repo {
		_, _ = io.WriteString(w, `{"default_branch":"`+s.def+`"}`)
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, repo+"/git/ref/heads/"); ok {
		switch {
		case len(s.refs) == 0:
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"message":"Git Repository is empty."}`)
		case s.refs[name] == "":
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = io.WriteString(w, `{"ref":"refs/heads/`+name+`","object":{"type":"commit","sha":"`+s.refs[name]+`"}}`)
		}
		return
	}
	if name, ok := strings.CutPrefix(r.URL.Path, repo+"/branches/"); ok && s.refs[name] != "" {
		_, _ = io.WriteString(w, `{}`)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func refClient(t *testing.T, s *refServer) *github.Client {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	return &github.Client{BaseURL: srv.URL, HTTP: srv.Client()}
}

func refToken(t *testing.T) domain.Secret {
	t.Helper()
	tok, err := domain.NewSecret("ghs_x")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// AC (KIN-308): the branch is created from the default branch's head, in one write that can only create.
func TestCreateBranchFromTheDefaultBranch(t *testing.T) {
	t.Parallel()
	s := &refServer{def: "release/next", refs: map[string]string{"release/next": "c1", "main": "c0"}}
	got := refClient(t, s).CreateBranch(t.Context(), refToken(t), "acme", "api", "dev")
	if !got.OK || !got.Created || got.From != "release/next" || got.SHA != "c1" || s.refs["dev"] != "c1" {
		t.Fatalf("%+v %v", got, s.refs)
	}
	if want := []string{`POST /repos/acme/api/git/refs {"ref":"refs/heads/dev","sha":"c1"}`}; !slices.Equal(s.writes, want) {
		t.Fatalf("writes %v", s.writes)
	}
}

// AC (KIN-308): a branch that exists is never moved.
func TestCreateBranchLeavesAnExistingOne(t *testing.T) {
	t.Parallel()
	s := &refServer{def: "main", refs: map[string]string{"main": "c9", "dev": "c5"}}
	got := refClient(t, s).CreateBranch(t.Context(), refToken(t), "acme", "api", "dev")
	if !got.OK || got.Created || s.refs["dev"] != "c5" || len(s.writes) != 1 {
		t.Fatalf("%+v %v %v", got, s.refs, s.writes)
	}
}

// AC (KIN-308): main/master are never created, whatever the spelling; nothing is sent.
func TestCreateBranchRefusesMain(t *testing.T) {
	t.Parallel()
	for _, b := range []string{"main", "master", "Main", "refs/heads/main"} {
		s := &refServer{def: "trunk", refs: map[string]string{"trunk": "c1"}}
		got := refClient(t, s).CreateBranch(t.Context(), refToken(t), "acme", "api", b)
		if got.OK || got.Code != "protected_branch" || len(s.writes) != 0 {
			t.Errorf("%s: %+v %v", b, got, s.writes)
		}
	}
}

// AC (KIN-308): each failure has its own code.
func TestCreateBranchFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		s    *refServer
		code string
	}{
		"empty repository":        {&refServer{def: "main", refs: map[string]string{}}, "empty_repository"},
		"no default branch there": {&refServer{def: "main", refs: map[string]string{"other": "c1"}}, "empty_repository"},
		"no right":                {&refServer{def: "main", refs: map[string]string{"main": "c1"}, refuse: http.StatusForbidden}, "forbidden"},
		"refused by a rule":       {&refServer{def: "main", refs: map[string]string{"main": "c1"}, refuse: http.StatusUnprocessableEntity}, "unprocessable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := refClient(t, tc.s).CreateBranch(t.Context(), refToken(t), "acme", "api", "dev")
			if got.OK || got.Created || got.Code != tc.code || tc.s.refs["dev"] != "" {
				t.Fatalf("%+v", got)
			}
		})
	}
}
