package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

type lister struct{}

func (lister) Projects(context.Context, string, domain.Secret, int) ([]domain.YouTrackProject, bool, error) {
	return []domain.YouTrackProject{{ID: "0-1", ShortName: "SHOP", Name: "Web shop"}, {ID: "0-2", ShortName: "OLD", Name: "Archive", Archived: true}}, false, nil
}

func TestYouTrackProjectsAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.YouTrackLister = lister{}
	const list, refresh, link = "/api/integrations/youtrack/projects", "/api/integrations/youtrack/projects/refresh", "/api/projects/p1/integrations/youtrack"
	if w := e.do(t, "owner", "GET", list, nil); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "not_configured") {
		t.Fatalf("not connected: %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "PUT", "/api/integrations/youtrack", YouTrackRequest{BaseURL: "https://acme.youtrack.cloud", Token: token}); w.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	for _, r := range [][2]string{{"GET", list}, {"POST", refresh}} {
		if w := e.do(t, "bob", r[0], r[1], nil); w.Code != http.StatusForbidden {
			t.Fatalf("non-owner %s: %d", r[0], w.Code)
		}
		if w := e.do(t, "", r[0], r[1], nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous %s: %d", r[0], w.Code)
		}
	}
	if v := decode[YouTrackProjects](t, e.do(t, "owner", "GET", list, nil)); v.ReadAt != nil || v.Check.Status != "none" || v.Projects == nil {
		t.Fatalf("never read: %+v", v)
	}
	w := e.do(t, "owner", "POST", refresh, nil)
	if w.Code != http.StatusAccepted || decode[YouTrackProjects](t, w).Check.Status != "pending" {
		t.Fatalf("refresh: %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "PUT", link, ShortNameRequest{ShortName: "SHPO"}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "youtrack_projects_pending") {
		t.Fatalf("while reading: %d %s", w.Code, w.Body)
	}
	e.outbox.Handle(app.TopicYouTrackProjects, e.svc.HandleYouTrackProjects)
	if _, err := e.outbox.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w := e.do(t, "owner", "PUT", link, ShortNameRequest{ShortName: "SHPO"}); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "youtrack_project_unknown") || !strings.Contains(w.Body.String(), `"field":"shortName"`) {
		t.Fatalf("typo: %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "PUT", link, ShortNameRequest{ShortName: "SHOP"}); w.Code != http.StatusOK || decode[ProjectIntegrations](t, w).YouTrackLink != "found" {
		t.Fatalf("link: %d %s", w.Code, w.Body)
	}
	v := decode[YouTrackProjects](t, e.do(t, "owner", "GET", list, nil))
	if v.Total != 2 || v.ReadAt == nil || v.Projects[0].LinkedTo == nil || *v.Projects[0].LinkedTo != (LinkedProject{ID: "p1", Name: "Alpha"}) || !v.Projects[1].Archived {
		t.Fatalf("list: %+v", v)
	}
	if v := decode[YouTrackProjects](t, e.do(t, "owner", "GET", list+"?query=arch", nil)); v.Total != 1 || v.Projects[0].ShortName != "OLD" {
		t.Fatalf("search: %+v", v)
	}
}
