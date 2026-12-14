package youtrack_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-252: an issue is read by its internal id with its newest comments; the state field may have another name, and
// the values of custom fields have different shapes.
func TestExportIssueReadsFieldsAndNewestComments(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/issues/2-7", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"2-7","idReadable":"KIN-7","project":{"shortName":"KIN"},"summary":"S","description":null,
			"resolved":null,"visibility":null,"attachments":[{"id":"1"}],"comments":[{"id":"1"},{"id":"2"},{"id":"3"}],"tags":[{"name":"ui"}],
			"customFields":[{"$type":"MultiUserIssueCustomField","name":"Reviewers","value":[]},
				{"$type":"SimpleIssueCustomField","name":"Points","value":5},{"$type":"TextIssueCustomField","name":"Note","value":"x"},
				{"$type":"StateMachineIssueCustomField","name":"Flow","value":{"name":"Doing"}},
				{"$type":"SingleEnumIssueCustomField","name":"Priority","value":null},
				{"$type":"PeriodIssueCustomField","name":"Spent time","value":{"minutes":999}},
				{"$type":"PeriodIssueCustomField","name":"Оценка","value":{"minutes":90}}]}`))
	})
	mux.HandleFunc("GET /api/issues/2-7/comments", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("$skip") != "1" || q.Get("$top") != "2" {
			t.Errorf("comments query = %v", q)
		}
		_, _ = w.Write([]byte(`[{"text":"b","created":1732450000123,"author":null},{"text":"c","created":1732450000124,"author":{"login":"jdoe","fullName":" "}}]`))
	})
	mux.HandleFunc("GET /api/issues/KIN-8", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"description":"` + strings.Repeat("a", 5<<20) + `"}`))
	})
	mux.HandleFunc("GET /api/issues/2-8", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"description":"` + strings.Repeat("a", 5<<20) + `"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	secret, _ := domain.NewYouTrackToken(tok)
	c := &youtrack.Client{HTTP: srv.Client()}
	i, err := c.ExportIssue(t.Context(), srv.URL, secret, "2-7", 2)
	if err != nil {
		t.Fatal(err)
	}
	if i.Key != "KIN-7" || i.State != "Doing" || i.Priority != "" || i.EstimateMinutes == nil || *i.EstimateMinutes != 90 ||
		i.Attachments != 1 || i.Restricted || i.Resolved || len(i.Tags) != 1 {
		t.Fatalf("issue = %+v", i)
	}
	if i.CommentsOmitted != 1 || len(i.Comments) != 2 || i.Comments[0].Author != "" || i.Comments[1].Author != "jdoe" {
		t.Fatalf("comments = %+v, omitted %d", i.Comments, i.CommentsOmitted)
	}
	if _, err := c.ExportIssue(t.Context(), srv.URL, secret, "2-8", 2); !errors.Is(err, app.ErrIssueUnusable) {
		t.Fatalf("too large = %v", err)
	}
	if _, err := c.IssueDescription(t.Context(), srv.URL, secret, "KIN-8"); !messaging.IsPermanent(err) || !strings.Contains(err.Error(), "Kindevai's limit") {
		t.Fatalf("an answer over our limit is asked for again: %v", err) // KIN-347
	}
	if _, err := c.ExportIssue(t.Context(), srv.URL, secret, "../admin", 2); err == nil {
		t.Fatal("an id that is not an internal id is accepted")
	}
}
