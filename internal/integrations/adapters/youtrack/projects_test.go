package youtrack_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func TestProjectsReadsPagesUpToTheLimit(t *testing.T) {
	t.Parallel()
	const all = 250
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/api/admin/projects" || r.Header.Get("Authorization") != "Bearer "+tok ||
			q.Get("fields") != "id,shortName,name,archived" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		skip, _ := strconv.Atoi(q.Get("$skip"))
		top, _ := strconv.Atoi(q.Get("$top"))
		page := []map[string]any{}
		for i := skip; i < min(skip+top, all); i++ {
			page = append(page, map[string]any{"id": fmt.Sprint("0-", i), "shortName": fmt.Sprint("P", i), "name": fmt.Sprint("Project ", i),
				"archived": i == 1, "$type": "Project"})
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(srv.Close)
	c := &youtrack.Client{HTTP: srv.Client()}
	secret, _ := domain.NewYouTrackToken(tok)
	ps, more, err := c.Projects(t.Context(), srv.URL, secret, 1000)
	if err != nil || more || len(ps) != all || ps[1] != (domain.YouTrackProject{ID: "0-1", ShortName: "P1", Name: "Project 1", Archived: true}) {
		t.Fatalf("%d projects, more %v, %v", len(ps), more, err)
	}
	for _, limit := range []int{200, 120} {
		if ps, more, err := c.Projects(t.Context(), srv.URL, secret, limit); err != nil || !more || len(ps) != limit {
			t.Fatalf("limit %d: %d projects, more %v, %v", limit, len(ps), more, err)
		}
	}
	if _, more, _ := c.Projects(t.Context(), srv.URL, secret, all); more {
		t.Fatal("a list that fits exactly is not cut")
	}
}

func TestProjectsNamesFailures(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]error{"/html": app.ErrYouTrackResponse, "/gone": domain.ErrNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if path == "/gone" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte("<html>"))
		}))
		t.Cleanup(srv.Close)
		secret, _ := domain.NewYouTrackToken(tok)
		if _, _, err := (&youtrack.Client{HTTP: srv.Client()}).Projects(t.Context(), srv.URL, secret, 10); !errors.Is(err, want) {
			t.Fatalf("%s: %v", path, err)
		}
	}
}
