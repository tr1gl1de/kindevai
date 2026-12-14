package youtrack_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

var queryTerm = regexp.MustCompile(`(project|tag): \{([^}]*)\}`)

// KIN-348: YouTrack refuses a search that names an unknown tag or project with the same HTTP 400; the client says which.
func TestUnknownTagOrProjectIsNamed(t *testing.T) {
	t.Parallel()
	known := map[string]bool{"project KIN": true, "tag kindevai": true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		terms := queryTerm.FindAllStringSubmatch(q, -1)
		bad := strings.Contains(q, "project: {ODD} tag: {kindevai}") // refused for a reason of its own
		for _, m := range terms {
			bad = bad || !known[m[1]+" "+m[2]] && m[2] != "ODD"
		}
		if bad {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"Bad Request","error_description":"Can't parse search query"}`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(srv.Close)
	secret, _ := domain.NewYouTrackToken(tok)
	c := &youtrack.Client{HTTP: srv.Client()}
	for _, x := range []struct {
		project, tag string
		want         error
	}{
		{"KIN", "kindevai", nil},
		{"KIN", "nope", app.ErrYouTrackTagMissing},
		{"GONE", "kindevai", app.ErrYouTrackProjectMissing},
		{"GONE", "nope", app.ErrYouTrackProjectMissing},
	} {
		if _, err := c.UpdatedIssues(t.Context(), srv.URL, secret, app.IssueQuery{ShortName: x.project, Tag: x.tag, Top: 5}); !errors.Is(err, x.want) {
			t.Errorf("%s/%s: %v, want %v", x.project, x.tag, err, x.want)
		}
	}
	_, err := c.UpdatedIssues(t.Context(), srv.URL, secret, app.IssueQuery{ShortName: "ODD", Tag: "kindevai", Top: 5})
	if err == nil || errors.Is(err, app.ErrYouTrackTagMissing) || errors.Is(err, app.ErrYouTrackProjectMissing) ||
		err.Error() != "youtrack: HTTP 400: Can't parse search query" {
		t.Errorf("another refusal: %v", err)
	}
}

// YouTrack's explanation reaches the log as one short line without credentials.
func TestErrorDetailIsBoundedAndSanitised(t *testing.T) {
	t.Parallel()
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	secret, _ := domain.NewYouTrackToken(tok)
	c := &youtrack.Client{HTTP: srv.Client()}
	for in, want := range map[string]string{
		`{"error_description":"line one\nline\u001b[31m two"}`:  "youtrack: HTTP 403: line one line [31m two",
		`{"error":"forbidden"}`:                                 "youtrack: HTTP 403: forbidden",
		`{"error_description":"your token ` + tok + ` is bad"}`: "youtrack: HTTP 403: your token [redacted] is bad",
		`<html>` + tok: "youtrack: HTTP 403",
		`{"error_description":"` + strings.Repeat("ж ", 5000) + `"}`: "",
	} {
		body = in
		_, err := c.Issue(t.Context(), srv.URL, secret, "KIN-1")
		if err == nil || want != "" && err.Error() != want || utf8.RuneCountInString(err.Error()) > 230 {
			t.Errorf("%.60s: %v", in, err)
		}
	}
}
